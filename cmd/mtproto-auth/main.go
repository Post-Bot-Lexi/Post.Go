// Run this command on a trusted local terminal only. It is not part of bot startup.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"

	"github.com/Post-Bot-Lexi/PostBot.go/internal/session"
	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/tg"
)

func terminal(args ...string) (string, error) {
	c := exec.Command("stty", args...)
	c.Stdin = os.Stdin
	out, e := c.Output()
	return strings.TrimSpace(string(out)), e
}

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
func (p prompts) Password(context.Context) (string, error) {
	return p.ask("Two-step verification password: ")
}
func (p prompts) Code(context.Context, *tg.AuthSentCode) (string, error) {
	return p.ask("Telegram login code: ")
}
func run(ctx context.Context) error {
	check := flag.Bool("existing", false, "Verify the existing MT_SESSION")
	flag.Parse()
	c := session.New(os.Getenv("API_ID"), os.Getenv("API_HASH"), os.Getenv("MT_SESSION"))
	if *check {
		_, e := c.Verify(ctx)
		if e == nil {
			fmt.Println("Existing user session verified.")
		}
		return e
	}
	mode, e := terminal("-g")
	if e != nil || mode == "" {
		return errors.New("use a private interactive terminal with stty")
	}
	if _, e = terminal("-echo"); e != nil {
		return e
	}
	defer terminal(mode)
	ui := prompts{auth.CodeOnly("", nil), bufio.NewReader(os.Stdin)}
	restore := context.AfterFunc(ctx, func() { terminal(mode); os.Stdin.Close() })
	defer restore()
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
