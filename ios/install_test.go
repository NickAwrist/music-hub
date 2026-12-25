//go:build linux

// Package ios tests install.sh using stubbed Apple developer tools.
package ios

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const team = "DEVELOPMENT_TEAM = ABCDE12345\n"

// install runs install.sh with these local settings and returns what it printed and
// which programs it ran. The phone has the app when installed is set, and Xcode
// builds one with the ID built.
func install(t *testing.T, settings, built string, installed bool, env ...string) (out, calls string, err error) {
	t.Helper()
	dir := t.TempDir()
	write := func(name, text string) {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	script, err := os.ReadFile("install.sh")
	if err != nil {
		t.Fatal(err)
	}
	write("install.sh", string(script))
	write("Signing.local.xcconfig", settings)
	for _, name := range []string{"cat", "dirname", "grep", "jq", "mkdir", "mktemp", "rm", "sed", "tail"} {
		path, err := exec.LookPath(name)
		if err != nil {
			t.Skipf("there is no %s", name)
		}
		if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, filepath.Join(dir, "bin", name)); err != nil {
			t.Fatal(err)
		}
	}
	apps := `{"result":{"apps":[]}}`
	if installed {
		apps = `{"result":{"apps":[{}]}}`
	}
	note := "#!/bin/bash\necho \"${0##*/} $*\" >>\"$HOME/calls\"\n"
	write("bin/xcodegen", note)
	write("bin/xcodebuild", note)
	write("bin/plutil", "#!/bin/bash\necho "+built+"\n")
	write("bin/ssh", note+`echo '{"link":"musichub://pair?url=a&code=123456"}'`+"\n")
	write("bin/xcrun", note+`while (($#)); do
	if [[ $1 == --json-output ]]; then into=$2; fi
	what+=" $1"
	shift
done
case $what in
*"list devices"*) echo '{"result":{"devices":[{"identifier":"phone","hardwareProperties":{"platform":"iOS","reality":"physical","productType":"iPhone1,1","udid":"udid"},"connectionProperties":{"pairingState":"paired","tunnelState":"connected"}}]}}' >"$into" ;;
*"info apps"*) echo '`+apps+`' >"$into" ;;
esac
`)
	c := exec.CommandContext(t.Context(), "/bin/bash", filepath.Join(dir, "install.sh"))
	c.Env = append([]string{"HOME=" + dir, "PATH=" + filepath.Join(dir, "bin")}, env...)
	raw, err := c.CombinedOutput()
	ran, readErr := os.ReadFile(filepath.Join(dir, "calls"))
	if readErr != nil && !os.IsNotExist(readErr) {
		t.Fatal(readErr)
	}
	return string(raw), string(ran), err
}

func TestInstall(t *testing.T) {
	const own = team + "HUB_BUNDLE_ID = net.someone.musichub\n"
	for name, tc := range map[string]struct {
		settings  string
		installed bool
		env       []string
		link      bool
	}{
		"update":            {own, true, nil, false},
		"first time":        {own + "HUB_HOST = server\n", false, nil, true},
		"host in the shell": {own, false, []string{"HUB_HOST=server"}, true},
	} {
		t.Run(name, func(t *testing.T) {
			out, calls, err := install(t, tc.settings, "net.someone.musichub", tc.installed, tc.env...)
			if err != nil || !strings.Contains(calls, "install app") {
				t.Fatalf("%v: %s\n%s", err, out, calls)
			}
			asked := strings.Contains(calls, "server ~/.local/bin/hub pair --no-wait --json")
			opened := strings.Contains(calls, "--payload-url musichub://pair?url=a&code=123456 net.someone.musichub")
			if asked != tc.link || opened != tc.link {
				t.Errorf("asked %v, opened %v:\n%s", asked, opened, calls)
			}
			if strings.Contains(out, "123456") {
				t.Error("it showed the code")
			}
		})
	}
}

// Installing under a different bundle ID creates a second app without the existing pairing.
func TestInstallRefuses(t *testing.T) {
	for name, tc := range map[string]struct{ settings, built, says string }{
		"no ID":            {team, "com.example.musichub", "bundle ID of your own"},
		"the example's ID": {team + "HUB_BUNDLE_ID = com.example.musichub\n", "com.example.musichub", "bundle ID of your own"},
		"another ID built": {team + "HUB_BUNDLE_ID = net.someone.musichub\nHUB_HOST = server\n", "com.example.musichub", "wasn't installed"},
		"no host":          {team + "HUB_BUNDLE_ID = net.someone.musichub\n", "net.someone.musichub", "HUB_HOST"},
	} {
		t.Run(name, func(t *testing.T) {
			out, calls, err := install(t, tc.settings, tc.built, false)
			if err == nil || !strings.Contains(out, tc.says) || strings.Contains(calls, "install app") {
				t.Errorf("%v: %s\n%s", err, out, calls)
			}
		})
	}
}
