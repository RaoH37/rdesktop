# monapp

Application desktop standalone (Linux / Windows / macOS) en Go,
client de messagerie **Carbonio**, avec **Fyne v2** pour l'interface, [gosoap](https://github.com/RaoH37/gosoap) pour l'API SOAP et **SQLite** (`modernc.org/sqlite`, en pur Go) pour le stockage.

## Prérequis

- Go ≥ 1.27, un compilateur C (Fyne utilise cgo pour OpenGL/GLFW)
- Ubuntu/Debian :
  ```bash
  sudo apt install gcc libgl1-mesa-dev libxcursor-dev libxrandr-dev \
                   libxinerama-dev libxi-dev libxxf86vm-dev
  ```

Côté utilisateur final, rien à installer : le binaire utilise uniquement les
bibliothèques graphiques du système (libGL/X11 sous Linux, opengl32 sous Windows).

## Build & run

```bash
go run ./cmd/monapp                                    # dev
go build -ldflags="-s -w" -o monapp ./cmd/monapp       # binaire (~29 Mo)
go vet ./... && go test ./...                          # qualité
```

Les données sont dans `os.UserConfigDir()/monapp/` (`~/.config/monapp/` sous Linux).

## Structure

```
cmd/monapp/         point d'entrée
internal/vault/     chiffrement des données locales (stdlib uniquement)
internal/store/     SQLite : app.db (comptes) + account.db par compte, migrations versionnées
internal/carbonio/  adaptateur au-dessus de gosoap (API SOAP Carbonio)
internal/account/   comptes : création, déverrouillage hors ligne, connexion, mot de passe
internal/sync/      moteur de synchronisation (squelette)
internal/ui/        Fyne : écrans, thème, composants maison (tooltip, drag'n'drop)
```

## Notes

- Multi-comptes. Au lancement : création du premier compte, ou choix d'un compte et saisie du mot de passe.
- Le mot de passe Carbonio n'est jamais stocké. Il déchiffre la clé du compte, ce qui permet d'ouvrir l'appli hors ligne.
- Les mails (`.eml`) et les métadonnées sensibles sont chiffrés (AES-256-GCM).
- La 2FA n'est pas encore gérée.
- Menu Aide > Démo des composants : fenêtre de référence des composants maison.
- Détails et règles du projet : voir `CLAUDE.md`.
