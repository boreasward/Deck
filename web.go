//go:build !e2e

package main

import (
	"deck/internal/probe"
	"github.com/egoist/mygo"
	"os"
)

func desktopHost(home string) probe.Host { return probe.NewHost(home, os.Environ()) }

func configureDesktop(_ *Deck, _ *mygo.WindowOptions) {}
