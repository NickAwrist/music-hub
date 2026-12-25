//go:build linux

package deploy

import (
	"bufio"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const secret = "c2VjcmV0LXNlY3JldA=="

func encoded(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

var token = encoded(`{"a":"account","t":"8a4bd0b1-0000-4000-8000-000000000000","s":"` + secret + `"}`)

// home provides a temporary HOME with stubbed executables that log their arguments to $HOME/calls.
type home struct {
	*testing.T
	dir string
}

func newHome(t *testing.T) home {
	h := home{t, t.TempDir()}
	h.write(".local/bin/cloudflared", "#!/bin/sh\necho cloudflared \"$@\" >>\"$HOME/calls\"\n")
	h.write(".config/systemd/user/musichub-tunnel.service", "")
	h.write("bin/systemctl", `#!/bin/sh
echo systemctl "$@" >>"$HOME/calls"
[ "$2" != restart ] || [ ! -e "$HOME/broken" ]
`)
	for _, name := range []string{"base64", "chmod", "mkdir", "mktemp", "mv", "rm", "stty"} {
		real, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		h.write("bin/"+name, fmt.Sprintf("#!/bin/sh\necho %s \"$@\" >>\"$HOME/calls\"\nexec %s \"$@\"\n", name, real))
	}
	return h
}

func (h home) write(name, text string) {
	h.Helper()
	path := filepath.Join(h.dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		h.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
		h.Fatal(err)
	}
}

// read returns a file's text, or "" when there is none.
func (h home) read(name string) string {
	h.Helper()
	text, err := os.ReadFile(filepath.Join(h.dir, name))
	if err != nil && !os.IsNotExist(err) {
		h.Fatal(err)
	}
	return string(text)
}

const saved = ".config/musichub/tunnel-token"

// run executes command with input on stdin and verifies no token leaks into output or logged calls.
func (h home) run(input string, command ...string) (string, error) {
	h.Helper()
	c := exec.CommandContext(h.Context(), command[0], command[1:]...)
	c.Env = []string{"HOME=" + h.dir, "PATH=" + filepath.Join(h.dir, "bin")}
	c.Stdin = strings.NewReader(input)
	out, err := c.CombinedOutput()
	for _, private := range []string{token, secret} {
		if strings.Contains(string(out)+h.read("calls"), private) {
			h.Error("the token got out")
		}
	}
	return string(out), err
}

// systemctl returns all logged systemctl and cloudflared invocations.
func (h home) systemctl() string {
	h.Helper()
	var asked []string
	for line := range strings.Lines(h.read("calls")) {
		if strings.HasPrefix(line, "systemctl") || strings.HasPrefix(line, "cloudflared") {
			asked = append(asked, line)
		}
	}
	return strings.Join(asked, "")
}

const turnsOn = "systemctl --user enable musichub-tunnel.service\nsystemctl --user restart musichub-tunnel.service\n"

func TestConnect(t *testing.T) {
	for name, input := range map[string]string{
		"token":           token + "\n",
		"no line end":     token,
		"install command": "sudo cloudflared service install " + token + "\n",
		"quoted":          `cloudflared.exe service install "` + token + `"` + "\r\n",
		"docker":          "docker run cloudflare/cloudflared:latest tunnel --no-autoupdate run --token " + token + "\n",
		"several lines":   "curl -L --output cloudflared.deb https://example.com/a.deb &&\n\nsudo dpkg -i cloudflared.deb &&\nsudo cloudflared service install " + token + "\necho more\n",
		"second try":      token[:40] + "\n" + token + "\n",
	} {
		t.Run(name, func(t *testing.T) {
			h := newHome(t)
			h.write(saved, "an older one") // which others could read
			out, err := h.run(input, "/bin/bash", "connect-tunnel.sh")
			if err != nil || !strings.Contains(out, "The tunnel is connected.") {
				t.Fatalf("%v: %s", err, out)
			}
			if h.read(saved) != token {
				t.Error("another token was saved")
			}
			files, err := os.ReadDir(filepath.Join(h.dir, ".config/musichub"))
			if err != nil || len(files) != 1 {
				t.Fatalf("%v, %v", files, err)
			}
			if about, err := files[0].Info(); err != nil || about.Mode() != 0o600 {
				t.Errorf("%v, %v", about.Mode(), err)
			}
			if got := h.systemctl(); got != turnsOn {
				t.Errorf("asked systemd\n%s", got)
			}
		})
	}
}

func TestConnectRefuses(t *testing.T) {
	for name, tc := range map[string]struct {
		input string
		args  []string
		says  string
	}{
		"nothing":       {"", nil, "No token provided"},
		"something":     {"hello\n", nil, "No token provided"},
		"half a token":  {token[:len(token)-8] + "\n", nil, "Incomplete or invalid tunnel token"},
		"another token": {encoded(`{"alg":"RS256","kid":"a"}`) + ".e30.c2ln\n", nil, "Incomplete or invalid tunnel token"},
		"an argument":   {token, []string{token}, "without arguments"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHome(t)
			h.write(saved, "kept")
			out, err := h.run(tc.input, append([]string{"/bin/bash", "connect-tunnel.sh"}, tc.args...)...)
			if err == nil || !strings.Contains(out, tc.says) {
				t.Errorf("%v: %s", err, out)
			}
			if h.read(saved) != "kept" || h.systemctl() != "" {
				t.Errorf("it went on: %s", h.read("calls"))
			}
		})
	}

	h := newHome(t)
	h.write("broken", "")
	if out, err := h.run(token, "/bin/bash", "connect-tunnel.sh"); err == nil || !strings.Contains(out, "The tunnel isn't connected") {
		t.Errorf("%v: %s", err, out)
	}
	h = newHome(t)
	if err := os.Remove(filepath.Join(h.dir, ".local/bin/cloudflared")); err != nil {
		t.Fatal(err)
	}
	if out, err := h.run(token, "/bin/bash", "connect-tunnel.sh"); err == nil || !strings.Contains(out, "make install-tunnel") {
		t.Errorf("%v: %s", err, out)
	}
}

// Verify pasted tokens and trailing lines are neither echoed nor passed to the shell,
// and that terminal echo is restored afterward.
func TestConnectInATerminal(t *testing.T) {
	terminal, err := exec.LookPath("script")
	if err != nil {
		t.Skip("there is no program to make a terminal")
	}
	h := newHome(t)
	c := exec.CommandContext(t.Context(), terminal, "-qec",
		`/bin/bash connect-tunnel.sh; stty -a; read -r -t 1 left; echo "left: $left."`, "/dev/null")
	c.Env = []string{"HOME=" + h.dir, "PATH=" + filepath.Join(h.dir, "bin"), "SHELL=/bin/bash"}
	in, err := c.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	screen, err := c.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	pasted := false
	lines := bufio.NewScanner(screen)
	for lines.Scan() {
		out.WriteString(lines.Text() + "\n")
		if !pasted && strings.Contains(lines.Text(), "Ctrl-C stops") {
			pasted = true
			if _, err := io.WriteString(in, "first line\nsudo cloudflared service install "+token+"\nlast line\n"); err != nil {
				t.Fatal(err)
			}
		}
	}
	shown := out.String()
	if err := c.Wait(); err != nil || !strings.Contains(shown, "The tunnel is connected.") || h.read(saved) != token {
		t.Fatalf("%v: %s", err, shown)
	}
	for _, hidden := range []string{"first line", token, "last line"} {
		if strings.Contains(shown, hidden) {
			t.Errorf("showed %q", hidden)
		}
	}
	if !strings.Contains(shown, "left: .") || !regexp.MustCompile(`\secho\s`).MatchString(shown) {
		t.Errorf("the terminal isn't as before: %s", shown)
	}
}

// Other services on the host may run cloudflared; ensure our scripts and units
// touch only musichub-tunnel.service.
func TestOnlyItsOwnService(t *testing.T) {
	file := func(name string) string {
		text, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(text)
	}
	_, target, found := strings.Cut(file("../Makefile"), "\ninstall-tunnel:")
	if !found {
		t.Fatal("there is no install-tunnel")
	}
	target, _, _ = strings.Cut(target, "\n\n")
	script := strings.ReplaceAll(file("connect-tunnel.sh"), `"$service"`, "musichub-tunnel.service")
	if !strings.Contains(script, "\nservice=musichub-tunnel.service\n") || strings.Count(script, "service=") != 1 {
		t.Error("the script's service isn't fixed")
	}
	byName := regexp.MustCompile(`\b(p?kill|killall|skill|pgrep|pidof|fuser|docker|sudo)\b|service (install|uninstall)`)
	systemd := regexp.MustCompile(`systemctl.*`)
	own := regexp.MustCompile(`^systemctl --user (daemon-reload|(enable|restart|try-restart) musichub-tunnel\.service(; then)?)$`)
	for name, text := range map[string]string{"script": script, "service": file("musichub-tunnel.service"), "make target": target} {
		if got := byName.FindString(text); got != "" {
			t.Errorf("the %s has %q", name, got)
		}
		for _, line := range systemd.FindAllString(text, -1) {
			if !own.MatchString(line) {
				t.Errorf("the %s has %q", name, line)
			}
		}
	}
	for _, line := range []string{"systemctl --user try-restart", "systemctl --user enable"} {
		if strings.Contains(target, line) != strings.Contains(line, "try-restart") {
			t.Errorf("install-tunnel and %q", line)
		}
	}
}
