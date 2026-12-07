package main

import (
	"context"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

// tokensOn sums the tokens the loop recorded on the UTC day of now. The
// journal is the ledger, so a restart does not reset the budget.
func tokensOn(ev swarm.Evolution, now time.Time) int {
	y, m, d := now.UTC().Date()
	total := 0
	for _, st := range ev.Timeline {
		if sy, sm, sd := st.At.UTC().Date(); sy == y && sm == m && sd == d {
			total += st.Tokens
		}
	}
	return total
}

// nextDay is the next UTC midnight after now.
func nextDay(now time.Time) time.Time {
	y, m, d := now.UTC().Date()
	return time.Date(y, m, d+1, 0, 0, 0, 0, time.UTC)
}

// sleep waits d or until ctx is done.
func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// rounds runs the rounds: cfg.Rounds of them, or until ctx is done when
// it is 0. It waits cfg.Every between two rounds, waits for the next UTC
// day once the day's tokens reach cfg.BudgetDay, and returns after
// cfg.StopAfter consecutive rounds that integrate nothing. Every wait
// reads the journal again, so an owner prompt added meanwhile steers the
// next round.
func (l *loop) rounds(ctx context.Context) error {
	now := l.cfg.Now
	if now == nil {
		now = time.Now
	}
	empty := 0
	for i := 0; l.cfg.Rounds == 0 || i < l.cfg.Rounds; i++ {
		if i > 0 && l.cfg.Every > 0 {
			if err := sleep(ctx, l.cfg.Every); err != nil {
				return nil // stopped between rounds
			}
		}
		if l.cfg.BudgetDay > 0 {
			ev, err := l.be.Evolution(ctx)
			if err != nil {
				return err
			}
			if spent := tokensOn(ev, now()); spent >= l.cfg.BudgetDay {
				if l.cfg.Rounds != 0 {
					l.logf("budget: %d of %d tokens spent today, stopping", spent, l.cfg.BudgetDay)
					return nil
				}
				wait := nextDay(now()).Sub(now())
				l.logf("budget: %d of %d tokens spent today, waiting %s", spent, l.cfg.BudgetDay, wait.Round(time.Second))
				if err := sleep(ctx, wait); err != nil {
					return nil
				}
			}
		}
		if err := l.round(ctx); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if l.integrated > 0 {
			empty = 0
			continue
		}
		empty++
		if l.cfg.StopAfter > 0 && empty >= l.cfg.StopAfter {
			l.logf("stop: %d consecutive rounds integrated nothing", empty)
			return nil
		}
	}
	return nil
}
