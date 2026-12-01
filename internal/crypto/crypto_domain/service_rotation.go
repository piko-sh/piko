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

package crypto_domain

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"piko.sh/piko/internal/crypto/crypto_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/wdk/goroutine"
)

var (
	// errKeyIDsEmpty is returned when either the old or new key ID is empty during key
	// rotation.
	errKeyIDsEmpty = errors.New("both oldKeyID and newKeyID must be non-empty")

	// errKeyIDsSame is returned when the old and new key IDs are identical during key
	// rotation.
	errKeyIDsSame = errors.New("old and new key IDs cannot be the same")

	// errKeyNotActive is returned when the provider reports that the key a rotation would
	// activate is not in the active state.
	errKeyNotActive = errors.New("key is not active at the provider")

	// errOldKeyNotActive is returned when the key a rotation would deprecate is not the
	// service's active key.
	errOldKeyNotActive = errors.New("old key is not the active key")

	// errOldKeyDeprecated is returned when the key a rotation would deprecate has already
	// been deprecated.
	errOldKeyDeprecated = errors.New("old key is already deprecated")
)

// RotateKey activates a provisioned encryption key and deprecates the old key.
//
// Existing ciphertext keeps its original key. Concurrent callers change the active and
// deprecated keys atomically. When the service uses the provider's configured key, the
// caller supplies its ID and the service skips the active-key comparison.
//
// Takes oldKeyID (string) which identifies the key to deprecate.
// Takes newKeyID (string) which identifies the provisioned key to activate.
//
// Returns error when either ID is empty, the IDs match, the provider cannot confirm the
// new key is available for encryption, or the old key is inactive or already deprecated.
func (s *cryptoService) RotateKey(ctx context.Context, oldKeyID, newKeyID string) error {
	ctx, l := logger_domain.From(ctx, log)
	if oldKeyID == "" || newKeyID == "" {
		return errKeyIDsEmpty
	}

	if oldKeyID == newKeyID {
		return errKeyIDsSame
	}

	provider, err := s.getProvider(ctx)
	if err != nil {
		return fmt.Errorf("getting provider for key rotation: %w", err)
	}
	providerType := string(goroutine.SafeCallValue(ctx, safeCallCryptoType, func() crypto_dto.ProviderType { return provider.Type() }))

	if err := verifyRotationTarget(ctx, provider, newKeyID); err != nil {
		s.recordOperationError(ctx, provider, opKeyRotation)
		return err
	}

	deprecatedCount, err := s.swapActiveKey(oldKeyID, newKeyID)
	if err != nil {
		s.recordOperationError(ctx, provider, opKeyRotation)
		return err
	}

	l.Internal(ctx, "Key rotation completed",
		logger_domain.String("old_key_id", oldKeyID),
		logger_domain.String("new_key_id", newKeyID),
		logger_domain.Int("deprecated_keys_count", deprecatedCount),
	)

	cryptoOperationCount.Add(ctx, 1,
		metricAttributes(
			attributeKeyOperation, opKeyRotation,
			attributeKeyProvider, providerType,
			attributeKeyStatus, statusSuccess,
		),
	)

	return nil
}

// DecryptAndReEncrypt decrypts ciphertext and optionally re-encrypts it if using a
// deprecated key, supporting gradual key rotation without explicit migration.
//
// Takes ciphertext (string) which is the encrypted value to decrypt and potentially
// re-encrypt with the active key.
//
// Returns plaintext (string) which is the decrypted value.
// Returns newCiphertext (string) which is the re-encrypted value using the active key, or
// empty if re-encryption did not occur.
// Returns wasReEncrypted (bool) which is true when the value was re-encrypted with the
// active key.
// Returns err (error) when decryption fails.
func (s *cryptoService) DecryptAndReEncrypt(ctx context.Context, ciphertext string) (plaintext, newCiphertext string, wasReEncrypted bool, err error) {
	ctx, l := logger_domain.From(ctx, log)
	plaintext, err = s.Decrypt(ctx, ciphertext)
	if err != nil {
		return "", "", false, err
	}

	metadata, metaErr := extractCiphertextMetadata(ciphertext)
	if metaErr != nil {
		return plaintext, "", false, nil
	}

	if !s.isDeprecatedKey(metadata.KeyID) {
		return plaintext, "", false, nil
	}

	if !s.enableAutoReEncrypt {
		l.Trace(ctx, "Data encrypted with deprecated key (auto re-encrypt disabled)",
			logger_domain.String("deprecated_key_id", metadata.KeyID),
			logger_domain.String("active_key_id", s.currentActiveKeyID()),
		)
		return plaintext, "", false, nil
	}

	newCiphertext, err = s.Encrypt(ctx, plaintext)
	if err != nil {
		l.Warn(ctx, "Failed to re-encrypt data with active key",
			logger_domain.String("deprecated_key_id", metadata.KeyID),
			logger_domain.String("active_key_id", s.currentActiveKeyID()),
			logger_domain.Error(err),
		)
		return plaintext, "", false, nil
	}

	l.Trace(ctx, "Data re-encrypted with active key",
		logger_domain.String("old_key_id", metadata.KeyID),
		logger_domain.String("new_key_id", s.currentActiveKeyID()),
	)

	provider, err2 := s.getProvider(ctx)
	providerType := "unknown"
	if err2 == nil {
		providerType = string(provider.Type())
	}

	cryptoOperationCount.Add(ctx, 1,
		metricAttributes(
			attributeKeyOperation, opAutoReencrypt,
			attributeKeyProvider, providerType,
			attributeKeyStatus, statusSuccess,
		),
	)

	return plaintext, newCiphertext, true, nil
}

// swapActiveKey deprecates oldKeyID and activates newKeyID under the key lock.
//
// The deprecated list is rebuilt rather than edited in place, so a slice handed to the
// service by its caller is never written to.
//
// Takes oldKeyID (string) which identifies the key to deprecate.
// Takes newKeyID (string) which identifies the key to activate.
//
// Returns int which is the number of deprecated keys after the swap.
// Returns error when oldKeyID is not the active key or is already deprecated.
//
// Concurrency: Safe for concurrent use.
func (s *cryptoService) swapActiveKey(oldKeyID, newKeyID string) (int, error) {
	s.keyMu.Lock()
	defer s.keyMu.Unlock()

	if s.activeKeyID != "" && s.activeKeyID != oldKeyID {
		return 0, fmt.Errorf("oldKeyID %q (current active: %q): %w", oldKeyID, s.activeKeyID, errOldKeyNotActive)
	}

	if slices.Contains(s.deprecatedKeyIDs, oldKeyID) {
		return 0, fmt.Errorf("oldKeyID %q: %w", oldKeyID, errOldKeyDeprecated)
	}

	deprecated := make([]string, 0, len(s.deprecatedKeyIDs)+1)
	for _, keyID := range s.deprecatedKeyIDs {
		if keyID != newKeyID {
			deprecated = append(deprecated, keyID)
		}
	}
	deprecated = append(deprecated, oldKeyID)
	s.deprecatedKeyIDs = deprecated
	s.activeKeyID = newKeyID
	return len(s.deprecatedKeyIDs), nil
}

// isDeprecatedKey checks if a given key ID is in the deprecated keys list.
//
// Takes keyID (string) which is the identifier to check.
//
// Returns bool which is true if the key is deprecated.
//
// Concurrency: Safe for concurrent use.
func (s *cryptoService) isDeprecatedKey(keyID string) bool {
	s.keyMu.RLock()
	defer s.keyMu.RUnlock()
	return slices.Contains(s.deprecatedKeyIDs, keyID)
}

// verifyRotationTarget confirms that the provider holds the key about to become active
// and that the key accepts new encryptions, so a rotation can never switch encryption to
// a key the provider would reject or silently ignore.
//
// Takes provider (EncryptionProvider) which is the provider that will encrypt with the
// new key.
// Takes newKeyID (string) which identifies the key to activate.
//
// Returns error when the provider cannot find the key or reports a status other than
// active.
func verifyRotationTarget(ctx context.Context, provider EncryptionProvider, newKeyID string) error {
	info, err := goroutine.SafeCall1(ctx, "crypto.GetKeyInfo", func() (*crypto_dto.KeyInfo, error) {
		return provider.GetKeyInfo(ctx, newKeyID)
	})
	if err != nil {
		return fmt.Errorf("newKeyID %q is not available from the provider (provision the key before rotating): %w", newKeyID, err)
	}
	if info == nil {
		return fmt.Errorf("newKeyID %q: %w", newKeyID, crypto_dto.ErrKeyNotFound)
	}
	if info.Status != "" && !info.CanEncrypt() {
		return fmt.Errorf("newKeyID %q cannot encrypt (status %q): %w", newKeyID, info.Status, errKeyNotActive)
	}
	return nil
}
