package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/encedo/encedo-bridge/ppa"
)

// passwordEnv gives the PPA's password to a bridge started without a terminal. Whoever can read
// the environment of the process can read it: prefer the prompt or the phone.
const passwordEnv = "ENCEDO_BRIDGE_PASSWORD"

// console is the person at the terminal, or whatever stands in for them.
type console struct {
	out    io.Writer
	tty    bool // somebody is there to be asked
	in     *bufio.Reader
	hidden func(ctx context.Context) ([]byte, error) // reads a line without showing it

	// A read of the terminal cannot be taken back. One that was started and not needed in the end
	// (Enter, while the phone was answered) stays open and serves the next question.
	open chan answer
}

type answer struct {
	line string
	err  error
}

func newConsole() *console {
	return &console{
		out: os.Stderr, tty: term.IsTerminal(int(os.Stdin.Fd())), in: bufio.NewReader(os.Stdin), hidden: readHidden,
	}
}

func (c *console) say(format string, args ...any) { fmt.Fprintf(c.out, format+"\n", args...) }

// next is where the next line arrives. Whoever takes the line calls taken.
func (c *console) next() <-chan answer {
	if c.open == nil {
		ch := make(chan answer, 1)
		c.open = ch
		go func() {
			line, err := c.in.ReadString('\n')
			if line != "" {
				err = nil
			}
			ch <- answer{strings.TrimRight(line, "\r\n"), err}
		}()
	}
	return c.open
}

func (c *console) taken() { c.open = nil }

func (c *console) line(ctx context.Context) (string, error) {
	select {
	case a := <-c.next():
		c.taken()
		return a.line, a.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (c *console) ask(ctx context.Context, question string) (string, error) {
	fmt.Fprint(c.out, question+" ")
	line, err := c.line(ctx)
	return strings.TrimSpace(line), err
}

// yes asks a question whose default answer is no.
func (c *console) yes(ctx context.Context, question string) (bool, error) {
	a, err := c.ask(ctx, question+" [y/N]")
	if err != nil {
		return false, err
	}
	a = strings.ToLower(a)
	return a == "y" || a == "yes", nil
}

func (c *console) password(ctx context.Context) ([]byte, error) {
	if p := os.Getenv(passwordEnv); p != "" {
		return []byte(p), nil
	}
	if !c.tty {
		line, err := c.line(ctx)
		if err != nil || line == "" {
			return nil, errors.New("no password given")
		}
		return []byte(line), nil
	}
	if c.open != nil { // the open read would take the password, and show it
		c.say("Press Enter to log in with the password, Ctrl+C to stop.")
		if _, err := c.line(ctx); err != nil {
			return nil, err
		}
	}
	fmt.Fprint(c.out, "PPA password: ")
	p, err := c.hidden(ctx)
	fmt.Fprintln(c.out)
	return p, err
}

// readHidden reads a line from the terminal with the echo off, and turns the echo back on when
// it is interrupted.
func readHidden(ctx context.Context) ([]byte, error) {
	fd := int(os.Stdin.Fd())
	before, err := term.GetState(fd)
	if err != nil {
		return nil, err
	}
	type result struct {
		p   []byte
		err error
	}
	ch := make(chan result, 1)
	go func() {
		p, err := term.ReadPassword(fd)
		ch <- result{p, err}
	}()
	select {
	case r := <-ch:
		return r.p, r.err
	case <-ctx.Done():
		term.Restore(fd, before)
		return nil, ctx.Err()
	}
}

// How to log in, as asked for on the command line.
type method int

const (
	auto         method = iota // the phone when one is paired, the password otherwise
	phoneOnly                  // -phone
	passwordOnly               // -password
)

// session logs in to one module, for as long as one command needs it.
type session struct {
	con    *console
	m      ppa.Module
	method method

	phone    ppa.Login // nil: not with the phone
	phones   string    // the paired phones, to say which one to pick up
	password []byte
}

// newSession finds out how to log in to m. note is shown on the phone.
func newSession(ctx context.Context, con *console, m ppa.Module, how method, note string) *session {
	s := &session{con: con, m: m, method: how, phones: "your phone"}
	if how == passwordOnly || (how == auto && os.Getenv(passwordEnv) != "") {
		return s
	}
	phones, err := ppa.PairedPhones(ctx, m)
	if len(phones) > 0 {
		s.phones = strings.Join(phones, ", ")
	}
	// With -phone the module's silence about its phones is no obstacle: the request says.
	if len(phones) > 0 || (how == phoneOnly && err != nil) {
		s.phone = ppa.Phone(m, note)
	}
	return s
}

// close forgets the password.
func (s *session) close() {
	clear(s.password)
	s.password, s.phone = nil, nil
}

// login is a ppa.Login.
func (s *session) login(ctx context.Context, scope string) (string, error) {
	if s.phone != nil {
		token, err := s.askPhone(ctx, scope)
		if err == nil || ctx.Err() != nil || s.method == phoneOnly || errors.Is(err, ppa.ErrRefused) {
			return token, err // a refusal is an answer: the password is not a way around it
		}
		if !errors.Is(err, errPassword) {
			s.con.say("The phone cannot be used: %v.", err)
		}
		s.phone = nil // the password from here on
	} else if s.method == phoneOnly {
		return "", errors.New("no phone is paired with this PPA")
	}
	if s.password == nil {
		p, err := s.con.password(ctx)
		if err != nil {
			return "", err
		}
		s.password = p
	}
	return ppa.Password(s.m, s.password)(ctx, scope)
}

// errPassword: Enter was pressed instead of answering on the phone.
var errPassword = errors.New("the password was chosen")

func (s *session) askPhone(ctx context.Context, scope string) (string, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		token string
		err   error
	}
	ch := make(chan result, 1)
	go func() {
		token, err := s.phone(ctx, scope)
		ch <- result{token, err}
	}()
	// A token from an earlier approval comes at once: nothing to say then.
	select {
	case r := <-ch:
		return r.token, r.err
	case <-time.After(100 * time.Millisecond):
	}
	s.con.say("Approve the request in the Encedo authenticator on %s (%d s).", s.phones, int(ppa.PhoneTimeout.Seconds()))
	var enter <-chan answer
	if s.con.tty && s.method == auto {
		s.con.say("Press Enter to use the password instead.")
		enter = s.con.next()
	}
	for {
		select {
		case r := <-ch:
			return r.token, r.err
		case a := <-enter:
			s.con.taken()
			if a.err == nil {
				return "", errPassword
			}
			enter = nil // the terminal is gone; the phone may still answer
		}
	}
}
