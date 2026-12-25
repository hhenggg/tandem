package server

import (
	"os"
	"path/filepath"
	"testing"
)

// fakeSSH puts a shell script named ssh on the PATH instead of the real one.
// The script can also use the system's commands, such as cat.
func fakeSSH(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte("#!/bin/sh\n"+script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/bin:/usr/bin")
}

func TestRun(t *testing.T) {
	args := filepath.Join(t.TempDir(), "args")
	t.Setenv("FAKE_ARGS", args)
	stdin := filepath.Join(t.TempDir(), "stdin")
	t.Setenv("FAKE_STDIN", stdin)
	fakeSSH(t, `printf '%s\n' "$@" > "$FAKE_ARGS"
cat > "$FAKE_STDIN"
echo hello
echo a warning >&2
`)

	out, err := Run("root@203.0.113.10", "echo hello there")
	if err != nil {
		t.Fatal(err)
	}
	if out != "hello\n" {
		t.Errorf("got output %q, want only stdout", out)
	}
	got, err := os.ReadFile(args)
	if err != nil {
		t.Fatal(err)
	}
	want := `-o
BatchMode=yes
-o
ConnectTimeout=5
-o
ConnectionAttempts=5
-o
ServerAliveInterval=5
--
root@203.0.113.10
if [ "$(id -u)" = 0 ]; then exec sh; else exec sudo -n sh; fi
`
	if string(got) != want {
		t.Errorf("got arguments %q, want %q", got, want)
	}
	got, err = os.ReadFile(stdin)
	if err != nil {
		t.Fatal(err)
	}
	if want := "main() {\necho hello there\n}\nmain </dev/null\n"; string(got) != want {
		t.Errorf("got stdin %q, want %q", got, want)
	}
}

func TestRunErrors(t *testing.T) {
	const address = "root@203.0.113.10"
	const cannot = "cannot connect to " + address + ":"
	tests := []struct {
		name   string
		code   string
		stderr string
		want   string // before stderr
	}{
		{"changed key", "255", "@ WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED! @\nHost key verification failed.",
			cannot + " the server's key is not the one this computer knows. If you did not reinstall the server, stop, as someone may be pretending to be it"},
		{"unknown key", "255", "Host key verification failed.",
			cannot + ` this computer does not know the server yet. Run "ssh root@203.0.113.10" once and check the fingerprint`},
		{"no access", "255", "root@203.0.113.10: Permission denied (publickey,password).",
			cannot + ` the server did not accept your key. Check the user name, and that "ssh root@203.0.113.10" works without a password`},
		{"unknown name", "255", "ssh: Could not resolve hostname server.example: nodename nor servname provided, or not known",
			cannot + " check server in x-tandem. For another port, use ssh://user@host:2222"},
		{"timeout", "255", "ssh: connect to host 203.0.113.10 port 22: Operation timed out",
			cannot + " no answer. Check the address and the firewall, and that the server is on"},
		{"refused", "255", "ssh: connect to host 203.0.113.10 port 22: Connection refused",
			cannot + " nothing answers on the SSH port. Check the port and that SSH runs on the server"},
		{"no hint", "255", "kex_exchange_identification: read: Connection reset by peer", cannot},
		{"command fails", "3", "no such file", "command failed on " + address + ":"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("FAKE_STDERR", tt.stderr)
			t.Setenv("FAKE_CODE", tt.code)
			fakeSSH(t, `echo "$FAKE_STDERR" >&2
exit "$FAKE_CODE"
`)
			_, err := Run(address, "true")
			want := tt.want + "\n" + tt.stderr
			if err == nil || err.Error() != want {
				t.Errorf("got error %v, want %q", err, want)
			}
		})
	}
}

func TestRunCommandFailsSilently(t *testing.T) {
	fakeSSH(t, "exit 3\n")
	_, err := Run("my-server", "false")
	want := "command failed on my-server:\nexit status 3"
	if err == nil || err.Error() != want {
		t.Errorf("got error %v, want %q", err, want)
	}
}

func TestRunWithoutSSH(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, err := Run("my-server", "true")
	want := "ssh was not found on this computer, install OpenSSH first"
	if err == nil || err.Error() != want {
		t.Errorf("got error %v, want %q", err, want)
	}
}

func TestRunWithoutRoot(t *testing.T) {
	const want = "the user must be root, or able to use sudo without a password\nsudo: a password is required"
	fakeSSH(t, "echo 'sudo: a password is required' >&2\nexit 1\n")
	if _, err := Run("my-server", "true"); err == nil || err.Error() != want {
		t.Errorf("got error %v, want %q", err, want)
	}
}
