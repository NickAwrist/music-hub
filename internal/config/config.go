// Package config loads paths, environment settings, and local keys for hub and hubd.
package config

import (
	"cmp"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/NickAwrist/music-hub/internal/catalog"
	"github.com/NickAwrist/music-hub/internal/fault"
)

// DefaultListen binds to loopback because phones connect through Tailscale.
const DefaultListen = "127.0.0.1:8210"

const keyFile = "local.key"

// StateDir returns $MUSICHUB_STATE or the XDG data directory for musichub.
func StateDir() (string, error) {
	if dir := os.Getenv("MUSICHUB_STATE"); dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cmp.Or(os.Getenv("XDG_DATA_HOME"), filepath.Join(home, ".local", "share")), "musichub"), nil
}

// HubURL returns $MUSICHUB_URL or the default local hubd URL.
func HubURL() string {
	return cmp.Or(os.Getenv("MUSICHUB_URL"), "http://"+DefaultListen)
}

// Address returns MUSICHUB_ADDRESS (without a trailing slash), or "" if unset.
func Address() (string, error) {
	address := strings.TrimSuffix(os.Getenv("MUSICHUB_ADDRESS"), "/")
	if address == "" {
		return "", nil
	}
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || address != u.Scheme+"://"+u.Host {
		return "", fault.New(fault.InvalidRequest, "config.address", "MUSICHUB_ADDRESS is %q. It should look like https://hub.example.ts.net:8210.", address)
	}
	return address, nil
}

// CatalogURL returns $MUSICHUB_CATALOG_URL or Apple's iTunes search base URL.
func CatalogURL() string {
	return cmp.Or(os.Getenv("MUSICHUB_CATALOG_URL"), catalog.ITunesURL)
}

// LocalKey reads the CLI authentication key from stateDir.
func LocalKey(stateDir string) (string, error) {
	path := filepath.Join(stateDir, keyFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fault.Wrap(fault.NotReady, "config.key", err, "Can't read the hub's local key at %s. Has hubd run on this machine?", path)
	}
	key := strings.TrimSpace(string(raw))
	if len(key) < 40 {
		return "", fault.New(fault.NotReady, "config.key", "%s does not hold a key.", path)
	}
	return key, nil
}

// EnsureLocalKey loads or creates local.key in stateDir with mode 0600.
func EnsureLocalKey(stateDir string) (string, error) {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(stateDir, keyFile)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		info, err := os.Stat(path)
		if err != nil {
			return "", err
		}
		if info.Mode().Perm()&0o077 != 0 {
			return "", fault.New(fault.NotReady, "config.key", "%s can be read by others. Set its mode to 0600.", path)
		}
		return LocalKey(stateDir)
	}
	if err != nil {
		return "", err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", errors.Join(err, f.Close())
	}
	key := base64.RawURLEncoding.EncodeToString(raw)
	_, err = f.WriteString(key + "\n")
	return key, errors.Join(err, f.Close())
}
