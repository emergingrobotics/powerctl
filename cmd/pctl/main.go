package main

import (
	"context"
	"os"
	"os/signal"

	"golang.org/x/term"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/driver/all"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	releaseSignalsOnCancel(ctx, stop)
	home, err := os.UserHomeDir()
	if err != nil {
		stop()
		os.Stderr.WriteString("pctl: locate home directory: " + err.Error() + "\n")
		os.Exit(ExitUsage)
	}
	code := run(ctx, os.Args[1:], Environment{
		Stdin:      os.Stdin,
		Stdout:     os.Stdout,
		Stderr:     os.Stderr,
		Getenv:     os.Getenv,
		LookupEnv:  os.LookupEnv,
		IsTerminal: func() bool { return term.IsTerminal(int(os.Stdin.Fd())) },
		HomeDir:    home,
		Registry:   all.Registry(),
		Clock:      powerctl.RealClock{},
	})
	stop()
	os.Exit(code)
}

// releaseSignalsOnCancel restores default signal handling as soon as the
// first Ctrl-C cancels ctx, so a second Ctrl-C kills a run that is slow to
// wind down.
func releaseSignalsOnCancel(ctx context.Context, stop context.CancelFunc) {
	go func() {
		<-ctx.Done()
		stop()
	}()
}
