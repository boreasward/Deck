//go:build e2e

package main

import (
	"deck/internal/probe"
	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/plugins/automation"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Only the automation executable uses a controlled date and test window identity.
func configureDesktop(b *Deck, opts *mygo.WindowOptions) {
	name := "DeckQA-" + os.Getenv("MYGO_AUTOMATION_SESSION")
	mygo.App.SetName(name)
	opts.Title = name
	if os.Getenv("DECK_TEST_MIN") == "1" {
		opts.Width = 960
		opts.Height = 600
	}
	if file := os.Getenv("DECK_TEST_DATE"); file != "" {
		b.session.SetClock(func() time.Time {
			now := time.Now()
			raw, err := os.ReadFile(file)
			if err != nil {
				return now
			}
			day, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(string(raw)), time.Local)
			if err != nil {
				return now
			}
			return day.Add(time.Duration(now.Hour())*time.Hour + time.Duration(now.Minute())*time.Minute + time.Duration(now.Second())*time.Second + time.Duration(now.Nanosecond()))
		})
	}
}

func desktopHost(home string) probe.Host {
	bin := filepath.Join(home, ".local", "bin")
	return probe.Host{Home: home, Dirs: []string{bin}, Env: []string{"HOME=" + home, "PATH=" + bin, "HC_SOCKET=" + filepath.Join(home, "hc.sock")}}
}
