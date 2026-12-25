// Package server runs commands on the server with the computer's own ssh.
package server

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// sshFailed is the exit code of ssh itself. Other codes come from the command.
const sshFailed = 255

// hints explain ssh's messages. The first match wins: the message about a
// changed key also says that host key verification failed.
var hints = []struct {
	message string
	hint    string // <address> stands for the server's address
}{
	{"REMOTE HOST IDENTIFICATION HAS CHANGED", "the server's key is not the one this computer knows. If you did not reinstall the server, stop, as someone may be pretending to be it"},
	{"Host key verification failed", `this computer does not know the server yet. Run "ssh <address>" once and check the fingerprint`},
	{"Permission denied", `the server did not accept your key. Check the user name, and that "ssh <address>" works without a password`},
	{"Could not resolve hostname", "check server in x-tandem. For another port, use ssh://user@host:2222"},
	{"timed out", "no answer. Check the address and the firewall, and that the server is on"},
	{"Connection refused", "nothing answers on the SSH port. Check the port and that SSH runs on the server"},
}

// Run runs a shell script on the server at address and returns what it printed.
// The script is sent through stdin, because it can hold secrets, and arguments
// show in the list of processes.
func Run(address, script string) (string, error) {
	cmd := exec.Command("ssh",
		// Never ask a question, so that Tandem cannot hang on one.
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=5",
		"-o", "ConnectionAttempts=5",
		// Notice a connection that dies midway. ssh gives up after 3 missed answers.
		"-o", "ServerAliveInterval=5",
		"--", address, "sh")
	// As a function, sh reads all of it first, so a lost connection cannot run
	// half a script, and the commands in it cannot read the rest of the script.
	cmd.Stdin = strings.NewReader("main() {\n" + script + "\n}\nmain </dev/null\n")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if err == nil {
		return stdout.String(), nil
	}
	if errors.Is(err, exec.ErrNotFound) {
		return "", errors.New("ssh was not found on this computer, install OpenSSH first")
	}

	message := strings.TrimSpace(stderr.String())
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == sshFailed {
		return "", connectError(address, message)
	}
	if message == "" {
		return "", fmt.Errorf("command failed on %s:\n%w", address, err)
	}
	return "", fmt.Errorf("command failed on %s:\n%s", address, message)
}

// connectError adds a hint to ssh's message when one fits.
func connectError(address, message string) error {
	for _, h := range hints {
		if strings.Contains(message, h.message) {
			hint := strings.ReplaceAll(h.hint, "<address>", address)
			return fmt.Errorf("cannot connect to %s: %s\n%s", address, hint, message)
		}
	}
	return fmt.Errorf("cannot connect to %s:\n%s", address, message)
}
