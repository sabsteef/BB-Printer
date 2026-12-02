package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"lanbridge/internal/auth"
)

const accountUsage = `usage:
  bridge user add [--generate] <name>      create a local account; prompts for the password (use docker compose exec -it)
  bridge user passwd [--generate] <name>   replace the password (also clears its login lock)
  bridge user list                         list account names
  bridge device list                       list registered devices
  bridge device revoke <id>                revoke a device credential

Without a terminal on stdin the password is read as one line from stdin. --generate creates a random
password and prints it once; it will land in any log or transcript that captures the output.`

// accountIO carries the streams for the password prompt so tests can fake them.
type accountIO struct {
	inRead io.Reader
	out    io.Writer
	isTTY  bool
	noEcho func(func() error) error
}

// runAccountCommand implements the offline `user` and `device` subcommands. They edit the data
// directory files directly; the running bridge notices the change on its next request.
func runAccountCommand(dataDir string, args []string, out io.Writer) error {
	return runAccountCommandIO(dataDir, args, accountIO{
		inRead: os.Stdin,
		out:    out,
		isTTY:  isTerminal(os.Stdin),
		noEcho: func(fn func() error) error { return withoutEcho(os.Stdin, fn) },
	})
}

func runAccountCommandIO(dataDir string, args []string, aio accountIO) error {
	out := aio.out
	generate := false
	rest := make([]string, 0, len(args))
	for _, a := range args {
		if a == "--generate" {
			generate = true
			continue
		}
		rest = append(rest, a)
	}
	args = rest
	switch {
	case len(args) == 3 && args[0] == "user" && args[1] == "add":
		return userPassword(dataDir, args[2], aio, generate, false)
	case len(args) == 3 && args[0] == "user" && args[1] == "passwd":
		return userPassword(dataDir, args[2], aio, generate, true)
	case generate:
		return errors.New(accountUsage)
	case len(args) == 2 && args[0] == "user" && args[1] == "list":
		users, err := auth.OpenUsers(dataDir)
		if err != nil {
			return err
		}
		for _, n := range users.Names() {
			fmt.Fprintln(out, n)
		}
		return nil
	case len(args) == 2 && args[0] == "device" && args[1] == "list":
		return deviceList(dataDir, out)
	case len(args) == 3 && args[0] == "device" && args[1] == "revoke":
		return deviceRevoke(dataDir, args[2], out)
	}
	return errors.New(accountUsage)
}

func userPassword(dataDir, name string, aio accountIO, generate, reset bool) error {
	users, err := auth.OpenUsers(dataDir)
	if err != nil {
		return err
	}
	if generate {
		set := (*auth.Users).Add
		if reset {
			set = (*auth.Users).ResetPassword
		}
		password, err := set(users, name)
		if err != nil {
			return err
		}
		fmt.Fprintf(aio.out, "WARNING: password for %s is shown once and now sits in this output: %s\n", name, password)
		return nil
	}
	password, err := readPassword(aio)
	if err != nil {
		return err
	}
	if reset {
		err = users.SetPassword(name, password)
	} else {
		err = users.AddWithPassword(name, password)
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(aio.out, "password set for %s\n", name)
	return nil
}

// readPassword prompts twice without echo on a terminal, or reads a single line from a pipe.
func readPassword(aio accountIO) (string, error) {
	if !aio.isTTY {
		pw, err := readLine(bufio.NewReader(aio.inRead))
		if err != nil {
			return "", err
		}
		return checkLength(pw)
	}
	r := bufio.NewReader(aio.inRead)
	var first, second string
	err := aio.noEcho(func() error {
		var err error
		fmt.Fprint(aio.out, "Wachtwoord: ")
		if first, err = readLine(r); err != nil {
			return err
		}
		fmt.Fprint(aio.out, "\nHerhaal wachtwoord: ")
		second, err = readLine(r)
		fmt.Fprintln(aio.out)
		return err
	})
	if err != nil {
		return "", err
	}
	if first != second {
		return "", errors.New("passwords do not match")
	}
	return checkLength(first)
}

func readLine(r *bufio.Reader) (string, error) {
	line, err := r.ReadString('\n')
	if err != nil && (!errors.Is(err, io.EOF) || line == "") {
		return "", errors.New("no password received")
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func checkLength(pw string) (string, error) {
	if len(pw) < auth.MinPasswordLength {
		return "", fmt.Errorf("password must be at least %d characters", auth.MinPasswordLength)
	}
	return pw, nil
}

func deviceList(dataDir string, out io.Writer) error {
	devices, err := auth.OpenDevices(dataDir, nil, nil)
	if err != nil {
		return err
	}
	list, err := devices.List()
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tNAME\tMETHOD\tUSER\tCREATED\tLAST SEEN\tSTATUS")
	for _, d := range list {
		status := "active"
		if d.Revoked != nil {
			status = "revoked"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", d.ID, d.Name, d.Method, d.User,
			d.Created.Format(time.DateTime), d.LastSeen.Format(time.DateTime), status)
	}
	return tw.Flush()
}

func deviceRevoke(dataDir, id string, out io.Writer) error {
	devices, err := auth.OpenDevices(dataDir, nil, nil)
	if err != nil {
		return err
	}
	dev, err := devices.Revoke(id)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "revoked device %s (%s)\n", dev.ID, dev.Name)
	return nil
}
