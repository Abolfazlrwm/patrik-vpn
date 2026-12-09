// Package daemon implements the privileged PATRIK VPN background service used
// by the desktop apps: it owns the device WireGuard key, runs the connection
// engine and exposes a token-protected localhost API to the unprivileged UI.
package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/patrikvpn/patrik-vpn/networking/wgkeys"
)

// KeyStore keeps the device private key. The key never leaves the daemon:
// the API only reveals public keys. On Windows the file is additionally
// encrypted with DPAPI; on all platforms it is readable by the service only.
type KeyStore struct {
	path string
	mu   sync.Mutex
	cur  *wgkeys.Key
	next *wgkeys.Key
}

type keyFile struct {
	Current string `json:"current"`
	Pending string `json:"pending,omitempty"`
}

// NewKeyStore opens (or lazily creates) the key file in dir.
func NewKeyStore(dir string) *KeyStore { return &KeyStore{path: filepath.Join(dir, "device-key.json")} }

func (k *KeyStore) load() error {
	if k.cur != nil {
		return nil
	}
	raw, err := os.ReadFile(k.path)
	if errors.Is(err, os.ErrNotExist) {
		key, err := wgkeys.GeneratePrivate()
		if err != nil {
			return err
		}
		k.cur = &key
		return k.save()
	}
	if err != nil {
		return err
	}
	plain, err := unprotect(raw)
	if err != nil {
		return fmt.Errorf("keystore: cannot decrypt device key: %w", err)
	}
	var f keyFile
	if err := json.Unmarshal(plain, &f); err != nil {
		return fmt.Errorf("keystore: corrupt key file: %w", err)
	}
	cur, err := wgkeys.Parse(f.Current)
	if err != nil {
		return err
	}
	k.cur = &cur
	if f.Pending != "" {
		if p, err := wgkeys.Parse(f.Pending); err == nil {
			k.next = &p
		}
	}
	return nil
}

func (k *KeyStore) save() error {
	f := keyFile{Current: k.cur.String()}
	if k.next != nil {
		f.Pending = k.next.String()
	}
	plain, _ := json.Marshal(f)
	sealed, err := protect(plain)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(k.path), 0o700); err != nil {
		return err
	}
	tmp := k.path + ".tmp"
	if err := os.WriteFile(tmp, sealed, 0o600); err != nil {
		return err
	}
	if err := restrictToService(tmp); err != nil {
		return err
	}
	return os.Rename(tmp, k.path)
}

// Private returns the active private key (engine use only).
func (k *KeyStore) Private() (wgkeys.Key, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.load(); err != nil {
		return wgkeys.Key{}, err
	}
	return *k.cur, nil
}

// Public returns the active public key.
func (k *KeyStore) Public() (wgkeys.Key, error) {
	priv, err := k.Private()
	if err != nil {
		return wgkeys.Key{}, err
	}
	return priv.Public(), nil
}

// Rotate creates a pending key; it becomes active on Commit once the control
// plane accepted its public key.
func (k *KeyStore) Rotate() (wgkeys.Key, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.load(); err != nil {
		return wgkeys.Key{}, err
	}
	key, err := wgkeys.GeneratePrivate()
	if err != nil {
		return wgkeys.Key{}, err
	}
	k.next = &key
	return key.Public(), k.save()
}

// Commit activates the pending key.
func (k *KeyStore) Commit() (wgkeys.Key, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.load(); err != nil {
		return wgkeys.Key{}, err
	}
	if k.next == nil {
		return wgkeys.Key{}, errors.New("keystore: no pending key")
	}
	k.cur, k.next = k.next, nil
	return k.cur.Public(), k.save()
}

// Discard drops the pending key.
func (k *KeyStore) Discard() error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.load(); err != nil {
		return err
	}
	k.next = nil
	return k.save()
}
