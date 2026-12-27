// Run this command on a trusted local terminal only. It is not part of bot startup.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"golang.org/x/term"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/Post-Bot-Lexi/PostBot.go/internal/session"
	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/tg"
)

type prompts struct {
	auth.UserAuthenticator
	reader *bufio.Reader
}

func (p prompts) ask(label string) (string, error) {
	fmt.Fprint(os.Stderr, label)
	line, e := p.reader.ReadString('\n')
	fmt.Fprintln(os.Stderr)
	return strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r"), e
}
func (p prompts) Phone(context.Context) (string, error) {
	return p.ask("Phone number with country code: ")
}
func (p prompts) secret(label string) (string, error) {
	fmt.Fprint(os.Stderr, label)
	v, e := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	return string(v), e
}
func (p prompts) Password(context.Context) (string, error) {
	return p.secret("Two-step verification password: ")
}
func (p prompts) Code(context.Context, *tg.AuthSentCode) (string, error) {
	return p.secret("Telegram login code: ")
}
func run(ctx context.Context) error {
	check := flag.Bool("existing", false, "Verify the existing MT_SESSION")
	flag.Parse()
	if !term.IsTerminal(int(os.Stdin.Fd())) && (!*check || os.Getenv("MT_SESSION") == "") {
		return errors.New("use an interactive terminal")
	}
	ui := prompts{auth.CodeOnly("", nil), bufio.NewReader(os.Stdin)}
	id, hash, encoded := os.Getenv("API_ID"), os.Getenv("API_HASH"), os.Getenv("MT_SESSION")
	var err error
	if id == "" {
		id, err = ui.ask("API_ID: ")
		if err != nil {
			return err
		}
	}
	if hash == "" {
		hash, err = ui.ask("API_HASH: ")
		if err != nil {
			return err
		}
	}
	if *check && encoded == "" {
		encoded, err = ui.ask("MT_SESSION: ")
		if err != nil {
			return err
		}
	}
	c := session.New(id, hash, encoded)
	if *check {
		_, e := c.Verify(ctx)
		if e == nil {
			fmt.Println("Existing user session verified.")
		}
		return e
	}
	fd := int(os.Stdin.Fd())
	state, e := term.GetState(fd)
	if e != nil {
		return e
	}
	defer term.Restore(fd, state)
	stop := context.AfterFunc(ctx, func() { term.Restore(fd, state); os.Stdin.Close() })
	defer stop()
	value, e := c.Login(ctx, ui)
	if e != nil {
		return e
	}
	fmt.Fprintln(os.Stderr, "Store this credential privately as MT_SESSION. Never send it in a chat.")
	fmt.Println(value)
	return nil
}
func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if run(ctx) != nil {
		fmt.Fprintln(os.Stderr, "Session setup failed. Check the application credentials, connection and local terminal.")
		os.Exit(1)
	}
}
