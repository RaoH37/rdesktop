package sync

import (
	"context"
	"time"
)

// Status est l'état du moteur, transmis à l'UI.
type Status struct {
	Running  bool      // passe en cours
	LastSync time.Time // fin de la dernière passe réussie
	Result   Result    // résumé de la dernière passe
	Err      error     // erreur de la dernière passe, nil si elle a réussi
}

// RetryDelay : délai avant une nouvelle passe après une erreur.
const RetryDelay = time.Minute

// Loop fait une passe tout de suite, puis toutes les interval, ou dès qu'un
// signal arrive sur wake. Après une erreur, la passe suivante a lieu après
// RetryDelay (si interval est plus long). S'arrête avec ctx.
// onStatus (peut être nil) est appelé au début et à la fin de chaque passe,
// depuis la goroutine de Loop.
func (e *Engine) Loop(ctx context.Context, interval time.Duration, wake <-chan struct{}, onStatus func(Status)) {
	e.CleanTemp()
	// Actions interrompues par un arrêt de l'appli : à renvoyer. En cas
	// d'échec, elles le seront au prochain lancement.
	_ = e.Mailbox.ResetSending(ctx)
	report := func(s Status) {
		if onStatus != nil {
			onStatus(s)
		}
	}
	var st Status
	for {
		st.Running = true
		report(st)
		res, err := e.Run(ctx)
		if ctx.Err() != nil {
			return
		}
		st = Status{LastSync: st.LastSync, Result: res, Err: err}
		if err == nil {
			st.LastSync = e.now()
		}
		report(st)

		delay := interval
		if err != nil && RetryDelay < delay {
			delay = RetryDelay
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-wake:
			timer.Stop()
		case <-timer.C:
		}
	}
}
