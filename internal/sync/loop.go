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

// Schedule règle le rythme de Loop.
type Schedule struct {
	// Interval : délai entre la fin d'une passe et la suivante, relu à
	// chaque attente (préférence modifiable pendant la boucle).
	Interval func() time.Duration
	// Wake : passe immédiate (peut être nil).
	Wake <-chan struct{}
	// Reschedule : Interval a changé ; l'attente en cours est recalculée
	// depuis la fin de la dernière passe, sans lancer de passe (peut être nil).
	Reschedule <-chan struct{}
}

// Every : Schedule à intervalle fixe.
func Every(d time.Duration) Schedule {
	return Schedule{Interval: func() time.Duration { return d }}
}

// Loop fait une passe tout de suite, puis toutes les sch.Interval, ou dès
// qu'un signal arrive sur sch.Wake. Après une erreur, la passe suivante a
// lieu après RetryDelay (si l'intervalle est plus long). S'arrête avec ctx.
// onStatus (peut être nil) est appelé au début et à la fin de chaque passe,
// depuis la goroutine de Loop.
func (e *Engine) Loop(ctx context.Context, sch Schedule, onStatus func(Status)) {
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

		if !wait(ctx, sch, time.Now(), err != nil) {
			return
		}
	}
}

// wait attend la passe suivante : faux si ctx est annulé.
func wait(ctx context.Context, sch Schedule, lastEnd time.Time, failed bool) bool {
	for {
		delay := sch.Interval()
		if failed && RetryDelay < delay {
			delay = RetryDelay
		}
		timer := time.NewTimer(time.Until(lastEnd.Add(delay)))
		select {
		case <-ctx.Done():
			timer.Stop()
			return false
		case <-sch.Wake:
			timer.Stop()
			return true
		case <-timer.C:
			return true
		case <-sch.Reschedule:
			timer.Stop() // nouvel intervalle : nouveau calcul
		}
	}
}
