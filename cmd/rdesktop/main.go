// Commande rdesktop : point d'entrée du client desktop Carbonio.
package main

import (
	"fmt"
	"log"
	"log/slog"
	"os"
	"runtime"

	"github.com/RaoH37/rdesktop/internal/account"
	"github.com/RaoH37/rdesktop/internal/applog"
	"github.com/RaoH37/rdesktop/internal/carbonio"
	"github.com/RaoH37/rdesktop/internal/keystore"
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

	// Journal : métadonnées seulement (voir internal/applog). Sans journal,
	// l'appli fonctionne quand même.
	logger, closer, err := applog.Open(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "journal indisponible :", err)
		logger = applog.Discard()
	} else {
		defer closer.Close()
	}
	logger.Info("démarrage", "os", runtime.GOOS, "arch", runtime.GOARCH, "go", runtime.Version())
	defer logger.Info("arrêt")

	client := &carbonio.Client{}
	svc, err := account.Open(root, client)
	if err != nil {
		logger.Error("ouverture de app.db impossible", applog.Err(err))
		return err
	}
	svc.Log = logger
	svc.Keys = keystore.System(root) // « se souvenir de moi sur cet ordinateur »
	svc.Remote = func(soapURL string, token carbonio.Token, trace *slog.Logger) appsync.Remote {
		return client.Mailbox(soapURL, token, trace)
	}
	defer svc.Close()

	ui.Run(svc) // bloque jusqu'à la fermeture de la fenêtre
	return nil
}
