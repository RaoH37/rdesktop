# monapp

Application desktop standalone (Linux / Windows / macOS) en Go,
avec **Fyne v2** pour l'interface et **SQLite** (`modernc.org/sqlite`, en pur Go) pour le stockage.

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
go build -ldflags="-s -w" -o monapp ./cmd/monapp       # binaire (~28 Mo)
go vet ./... && go test ./...                          # qualité
```

La base est créée dans `os.UserConfigDir()/monapp/monapp.db`
(`~/.config/monapp/monapp.db` sous Linux).

## Structure

```
cmd/monapp/        point d'entrée : ouvre la base, compte le lancement, lance l'UI
internal/store/    SQLite : ouverture, migrations versionnées (schema_migrations), requêtes
internal/sync/     client de synchronisation : interface Client + HTTPClient vide
internal/ui/       Fyne : thème, fenêtre de démo, tooltip, drag'n'drop
```

## Notes

- **Migrations** : ajouter une entrée à la fin de `migrations` dans
  `internal/store/migrations.go` (ne jamais modifier une migration existante).
- **Police** : le thème utilise la police d'interface du système
  (GNOME via `gsettings`/`fc-match`, Segoe UI sous Windows), sinon la police intégrée de Fyne.
- **Tooltip et drag'n'drop interne** : absents de Fyne, implémentés dans
  `internal/ui` avec les API publiques (`desktop.Hoverable`, `fyne.Draggable`)
  et une couche overlay non interactive.
- Le package `internal/sync` masque le `sync` de la stdlib : l'importer avec un alias.
