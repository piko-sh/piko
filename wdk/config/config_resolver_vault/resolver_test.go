// Copyright 2026 PolitePixels Limited
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// This project stands against fascism, authoritarianism, and all forms of
// oppression. We built this to empower people, not to enable those who would
// strip others of their rights and dignity.

package config_resolver_vault

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/hashicorp/vault/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/wdk/config"
)

func TestGetPrefix(t *testing.T) {
	t.Parallel()

	r := &Resolver{}

	assert.Equal(t, "vault:", r.GetPrefix())
}

func TestResolve_ValidationErrors(t *testing.T) {
	t.Parallel()

	r := &Resolver{}

	t.Run("empty path", func(t *testing.T) {
		t.Parallel()

		_, err := r.Resolve(context.Background(), "")
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "path must not be empty")
	})

	t.Run("only json key separator", func(t *testing.T) {
		t.Parallel()

		_, err := r.Resolve(context.Background(), "#mykey")
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "path must not be empty")
	})

	t.Run("missing mount point", func(t *testing.T) {
		t.Parallel()

		_, err := r.Resolve(context.Background(), "no-slash")
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "must include mount point")
	})
}

var (
	_ config.Resolver = (*Resolver)(nil)
)

const (
	// fakeVaultSecretPath is the only KV v2 path the fake Vault server answers.
	fakeVaultSecretPath = "/v1/secret/data/my-app/production"
)

func newFakeVaultResolver(t *testing.T) (*Resolver, func() []string) {
	t.Helper()

	var (
		mu        sync.Mutex
		requested []string
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requested = append(requested, r.URL.Path)
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != fakeVaultSecretPath {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errors":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":{"data":{"db_password":"hunter2","port":5432},` +
			`"metadata":{"version":3,"created_time":"2026-01-01T00:00:00Z","deletion_time":"","destroyed":false}}}`))
	}))
	t.Cleanup(server.Close)

	cfg := api.DefaultConfig()
	cfg.Address = server.URL
	cfg.HttpClient = &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	client, err := api.NewClient(cfg)
	require.NoError(t, err)
	client.SetToken("test-token")

	return &Resolver{client: client}, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), requested...)
	}
}

func TestResolve_KVv2(t *testing.T) {
	t.Run("json key reads mount and path without a data segment", func(t *testing.T) {
		r, requested := newFakeVaultResolver(t)

		got, err := r.Resolve(context.Background(), "secret/my-app/production#db_password")
		require.NoError(t, err)
		assert.Equal(t, "hunter2", got)
		assert.Equal(t, []string{fakeVaultSecretPath}, requested())
	})

	t.Run("non-string value is formatted", func(t *testing.T) {
		r, _ := newFakeVaultResolver(t)

		got, err := r.Resolve(context.Background(), "secret/my-app/production#port")
		require.NoError(t, err)
		assert.Equal(t, "5432", got)
	})

	t.Run("whole secret as json", func(t *testing.T) {
		r, _ := newFakeVaultResolver(t)

		got, err := r.Resolve(context.Background(), "secret/my-app/production")
		require.NoError(t, err)
		assert.JSONEq(t, `{"db_password":"hunter2","port":5432}`, got)
	})

	t.Run("missing key", func(t *testing.T) {
		r, _ := newFakeVaultResolver(t)

		_, err := r.Resolve(context.Background(), "secret/my-app/production#nope")
		require.Error(t, err)
		assert.Contains(t, err.Error(), `key "nope" not found`)
	})

	t.Run("missing secret", func(t *testing.T) {
		r, _ := newFakeVaultResolver(t)

		_, err := r.Resolve(context.Background(), "secret/other#db_password")
		require.Error(t, err)
	})
}
