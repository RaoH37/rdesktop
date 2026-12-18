// Commande monapp : point d'entrée de l'application desktop.
package main

import (
	"context"
	"log"

	"github.com/RaoH37/rdesktop/internal/store"
	"github.com/RaoH37/rdesktop/internal/ui"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	path, err := store.DefaultPath()
	if err != nil {
		return err
	}

	// Ouverture + migrations au démarrage.
	st, err := store.Open(path)
	if err != nil {
		return err
	}
	defer st.Close()

	if _, err := st.IncrementLaunchCount(context.Background()); err != nil {
		return err
	}

	ui.Run(st, path) // bloque jusqu'à la fermeture de la fenêtre
	return nil
}
