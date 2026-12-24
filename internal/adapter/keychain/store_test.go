// Copyright 2026 ALTESSA SOLUTIONS INC.
// Use of this source code is governed by the MIT license that can be found in
// the LICENSE file.

package keychain_test

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/altessa-s/rmcloud-go"

	"github.com/altessa-s/rmctl/internal/adapter/keychain"
)

// memory is a Keychain in a map, with a failure to inject per operation.
type memory struct {
	mu     sync.Mutex
	items  map[string]string
	labels map[string]string
	fail   map[string]error
}

// newMemory returns an empty memory keychain with no failures set.
func newMemory() *memory {
	return &memory{items: map[string]string{}, labels: map[string]string{}, fail: map[string]error{}}
}

// Get returns the stored value for the service and account, or the failure set for "get".
func (m *memory) Get(service, account string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.fail["get"]; err != nil {
		return "", false, err
	}

	v, ok := m.items[service+"|"+account]

	return v, ok, nil
}

// Put stores the value and its label under the service and account, or returns the failure set for
// "put".
func (m *memory) Put(service, account, label, value string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.fail["put"]; err != nil {
		return err
	}

	m.items[service+"|"+account] = value
	m.labels[service+"|"+account] = label

	return nil
}

// Delete removes the item, or returns the failure set for "delete"; deleting a missing item
// succeeds.
func (m *memory) Delete(service, account string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.fail["delete"]; err != nil {
		return err
	}

	delete(m.items, service+"|"+account)

	return nil
}

// TestStore pins that Save overwrites, Secret reads the latest value, items carry a per-profile
// label and are not visible to another profile, Forget succeeds even for a missing item, and
// Location names the service and profile.
func TestStore(t *testing.T) {
	t.Parallel()

	mem := newMemory()
	s := keychain.NewWith(mem, "svc", "work")

	ctx := t.Context()
	if _, ok, err := s.Secret(ctx, rmcloud.SecretDeviceToken); ok || err != nil {
		t.Fatalf("%v %v", ok, err)
	}

	if err := s.Save(ctx, rmcloud.SecretDeviceToken, "v1"); err != nil {
		t.Fatal(err)
	}

	if err := s.Save(ctx, rmcloud.SecretDeviceToken, "v2"); err != nil {
		t.Fatal(err)
	}

	if v, ok, err := s.Secret(ctx, rmcloud.SecretDeviceToken); v != "v2" || !ok || err != nil {
		t.Fatalf("%q %v %v", v, ok, err)
	}
	// Each profile's items are its own, filed under the service.
	if mem.labels["svc|work/deviceToken"] != "rmctl work deviceToken" {
		t.Fatalf("%v", mem.labels)
	}

	other := keychain.NewWith(mem, "svc", "home")
	if _, ok, _ := other.Secret(ctx, rmcloud.SecretDeviceToken); ok {
		t.Fatal("a profile read another's token")
	}

	if err := s.Forget(ctx, rmcloud.SecretDeviceToken); err != nil {
		t.Fatal(err)
	}

	if err := s.Forget(ctx, rmcloud.SecretDeviceToken); err != nil {
		t.Fatal("forgetting a missing token failed:", err)
	}

	if !strings.Contains(s.Location(), "svc") || !strings.Contains(s.Location(), "work/") {
		t.Fatal(s.Location())
	}
}

// A failure names the operation and the secret, and never the value.
func TestStoreErrorsCarryNoValue(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	for _, op := range []string{"get", "put", "delete"} {
		mem := newMemory()
		mem.fail[op] = errors.New("errSecInteractionNotAllowed")
		s := keychain.NewWith(mem, "svc", "work")

		var err error

		switch op {
		case "get":
			_, _, err = s.Secret(ctx, rmcloud.SecretUserToken)
		case "put":
			err = s.Save(ctx, rmcloud.SecretUserToken, "very-secret-value")
		case "delete":
			err = s.Forget(ctx, rmcloud.SecretUserToken)
		}

		if err == nil || !strings.Contains(err.Error(), "userToken") || strings.Contains(err.Error(), "very-secret-value") {
			t.Errorf("%s: %v", op, err)
		}
	}
}

// TestStoreNeedsAServiceAndAProfile pins that NewWith panics for an empty service or an empty
// profile, and that New returns a store for the default service.
func TestStoreNeedsAServiceAndAProfile(t *testing.T) {
	t.Parallel()

	for _, args := range [][2]string{{"", "work"}, {"svc", ""}} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%v: no panic", args)
				}
			}()

			keychain.NewWith(newMemory(), args[0], args[1])
		}()
	}

	if keychain.New(keychain.DefaultService, "work") == nil {
		t.Fatal("New")
	}
}
