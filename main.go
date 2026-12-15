// Command mailyazi is a terminal email browser in the style of yazi. All mail
// access goes through the himalaya command.
package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	tea "charm.land/bubbletea/v2"

	"mailyazi/internal/config"
	"mailyazi/internal/himalaya"
	"mailyazi/internal/ui"
	"mailyazi/internal/viewer"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "mailyazi:", err)
		os.Exit(1)
	}
}

func run() error {
	path := flag.String("config", config.Path(), "mailyazi settings `file`")
	mailConfig := flag.String("c", "", "himalaya config `file`")
	account := flag.String("a", "", "himalaya `account`")
	print := flag.Bool("print-config", false, "print the default settings and exit")
	flag.Parse()
	if *print {
		fmt.Print(config.Default)
		return nil
	}
	if flag.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", flag.Arg(0))
	}
	cfg, err := config.Load(*path)
	if err != nil {
		return err
	}
	if *mailConfig != "" {
		cfg.Himalaya.Config = *mailConfig
	}
	if *account != "" {
		cfg.Himalaya.Account = *account
	}

	viewer.Clean() // files left by a crash
	defer viewer.Clean()
	hangup := make(chan os.Signal, 1) // the terminal window was closed
	signal.Notify(hangup, syscall.SIGHUP)
	go func() {
		<-hangup
		viewer.Clean()
		os.Exit(1)
	}()

	model := ui.New(himalaya.New(himalaya.Options{Command: cfg.Himalaya.Command, Config: cfg.Himalaya.Config,
		Account: cfg.Himalaya.Account, HasAttachment: cfg.AttachmentMarks,
		Timeout: cfg.Himalaya.Timeout, SendTimeout: cfg.Himalaya.SendTimeout}), cfg)
	_, err = tea.NewProgram(model).Run()
	if draft := model.PendingDraft(); draft != "" {
		fmt.Println("Your unfinished draft is kept at", draft)
	}
	return err
}
