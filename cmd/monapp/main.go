// Commande monapp : point d'entrée du client desktop Carbonio.
package main

import (
	"log"

	"github.com/RaoH37/rdesktop/internal/account"
	"github.com/RaoH37/rdesktop/internal/carbonio"
	"github.com/RaoH37/rdesktop/internal/store"
	appsync "github.com/RaoH37/rdesktop/internal/sync"
	"github.com/RaoH37/rdesktop/internal/ui"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	root, err := store.DefaultRoot()
	if err != nil {
		return err
	}
	client := &carbonio.Client{}
	svc, err := account.Open(root, client)
	if err != nil {
		return err
	}
	svc.Remote = func(soapURL string, token carbonio.Token) appsync.Remote {
		return client.Mailbox(soapURL, token)
	}
	defer svc.Close()

	ui.Run(svc) // bloque jusqu'à la fermeture de la fenêtre
	return nil
}
