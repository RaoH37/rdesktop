package store

// Mailbox est la base propre à un compte (account.db), chiffrée.
type Mailbox struct {
	*db
}

// OpenMailbox ouvre (ou crée) la base d'un compte, chiffrée par key
// (KeySize octets, voir vault.DatabaseKey), et applique ses migrations.
// ErrWrongKey si elle ne se lit pas avec key.
func OpenMailbox(path string, key []byte) (*Mailbox, error) {
	if key == nil {
		return nil, ErrWrongKey
	}
	d, err := openDB(path, key, accountMigrations)
	if err != nil {
		return nil, err
	}
	return &Mailbox{d}, nil
}
