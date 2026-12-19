package vault

// Chiffrement de fichiers (.eml, pièces jointes) par blocs.
//
// Format :
//
//	"MAE1" (4 octets) | sel (32 octets) | bloc 0 | bloc 1 | … | bloc final
//	bloc = AES-256-GCM(64 Kio de clair max) + tag 16 octets
//
// - Clé du fichier = HKDF-SHA256(DEK, sel aléatoire) : chaque fichier a sa
//   clé, donc pas de limite sur le nombre de fichiers chiffrés.
// - Nonce = compteur de bloc (8 octets) + drapeau « dernier bloc » : un bloc
//   déplacé, supprimé ou un fichier tronqué est détecté au déchiffrement.
// - aad (ex. "eml:<compte>:<id message>") lie le fichier à son message.
// - Lecture et écriture en flux : une grosse pièce jointe ne passe jamais
//   entièrement en mémoire.

import (
	"bufio"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
)

const (
	streamMagic     = "MAE1"
	streamSaltSize  = 32
	chunkSize       = 64 * 1024
	tagSize         = 16
	encChunkSize    = chunkSize + tagSize
	streamKeyInfo   = "rdesktop/file"
	lastChunkMarker = 1
)

func (v *Vault) fileAEAD(salt []byte) (cipher.AEAD, error) {
	key, err := hkdf.Key(sha256.New, v.dek, salt, streamKeyInfo, keySize)
	if err != nil {
		return nil, err
	}
	return newGCM(key)
}

func chunkNonce(counter uint64, last bool) []byte {
	nonce := make([]byte, 12)
	binary.BigEndian.PutUint64(nonce, counter)
	if last {
		nonce[11] = lastChunkMarker
	}
	return nonce
}

// ── Écriture ──

type streamWriter struct {
	w       io.Writer
	aead    cipher.AEAD
	aad     []byte
	buf     []byte
	counter uint64
	closed  bool
}

// NewWriter renvoie un writer qui chiffre vers w. Close est OBLIGATOIRE :
// il écrit le bloc final (sans lui, le fichier est considéré tronqué).
// Close ne ferme pas w.
func (v *Vault) NewWriter(w io.Writer, aad []byte) (io.WriteCloser, error) {
	salt := make([]byte, streamSaltSize)
	rand.Read(salt)
	aead, err := v.fileAEAD(salt)
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(append([]byte(streamMagic), salt...)); err != nil {
		return nil, err
	}
	return &streamWriter{w: w, aead: aead, aad: aad, buf: make([]byte, 0, chunkSize)}, nil
}

func (s *streamWriter) Write(p []byte) (int, error) {
	if s.closed {
		return 0, errors.New("vault: écriture après Close")
	}
	n := 0
	for len(p) > 0 {
		// Un bloc plein n'est écrit que lorsqu'une donnée suivante arrive :
		// on sait alors que ce n'est pas le dernier.
		if len(s.buf) == chunkSize {
			if err := s.flush(false); err != nil {
				return n, err
			}
		}
		k := copy(s.buf[len(s.buf):chunkSize], p)
		s.buf = s.buf[:len(s.buf)+k]
		p = p[k:]
		n += k
	}
	return n, nil
}

func (s *streamWriter) flush(last bool) error {
	out := s.aead.Seal(nil, chunkNonce(s.counter, last), s.buf, s.aad)
	s.counter++
	s.buf = s.buf[:0]
	_, err := s.w.Write(out)
	return err
}

func (s *streamWriter) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	return s.flush(true)
}

// ── Lecture ──

type streamReader struct {
	r       *bufio.Reader
	aead    cipher.AEAD
	aad     []byte
	enc     []byte
	plain   []byte // clair déchiffré pas encore rendu
	counter uint64
	done    bool
	err     error
}

// NewReader renvoie un reader qui déchiffre r. Une erreur ErrCorrupted est
// renvoyée si le contenu a été modifié, tronqué, ou si aad ne correspond pas.
func (v *Vault) NewReader(r io.Reader, aad []byte) (io.Reader, error) {
	br := bufio.NewReaderSize(r, encChunkSize+1)
	header := make([]byte, len(streamMagic)+streamSaltSize)
	if _, err := io.ReadFull(br, header); err != nil || string(header[:len(streamMagic)]) != streamMagic {
		return nil, ErrCorrupted
	}
	aead, err := v.fileAEAD(header[len(streamMagic):])
	if err != nil {
		return nil, err
	}
	return &streamReader{r: br, aead: aead, aad: aad, enc: make([]byte, encChunkSize)}, nil
}

func (s *streamReader) Read(p []byte) (int, error) {
	for len(s.plain) == 0 {
		if s.err != nil {
			return 0, s.err
		}
		if s.done {
			return 0, io.EOF
		}
		s.err = s.next()
	}
	n := copy(p, s.plain)
	s.plain = s.plain[n:]
	return n, nil
}

// next lit et déchiffre le bloc suivant.
func (s *streamReader) next() error {
	n, err := io.ReadFull(s.r, s.enc)
	last := false
	switch {
	case err == io.ErrUnexpectedEOF || err == io.EOF:
		last = true // bloc incomplet : forcément le dernier
	case err != nil:
		return err
	default:
		// Bloc plein : c'est le dernier s'il n'y a plus rien derrière.
		if _, perr := s.r.Peek(1); perr == io.EOF {
			last = true
		} else if perr != nil {
			return perr
		}
	}
	if n < tagSize {
		return ErrCorrupted // fichier tronqué (pas de bloc final)
	}
	plain, oerr := s.aead.Open(s.enc[:0:0], chunkNonce(s.counter, last), s.enc[:n], s.aad)
	if oerr != nil {
		return ErrCorrupted
	}
	s.counter++
	s.plain = plain
	s.done = last
	return nil
}
