// Package vault provides the encrypted document store used by Lalinterm.
//
// The vault derives a key-encryption key from the master password with
// Argon2id, wraps a random data-encryption key with XChaCha20-Poly1305, and
// encrypts the JSON document with the data-encryption key. The master password
// is never persisted.
package vault

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// ServiceName is the keyring service used for the optional DEK entry.
	ServiceName = "lalinterm"

	lockoutThreshold = 3
	lockoutBase      = time.Second
	lockoutMax       = 30 * time.Second
)

var (
	// ErrLocked means the vault must be unlocked before the operation.
	ErrLocked = errors.New("vault: locked")
	// ErrNotInitialized means no vault file exists yet.
	ErrNotInitialized = errors.New("vault: not initialized")
	// ErrAlreadyInitialized means Create was called for an existing vault.
	ErrAlreadyInitialized = errors.New("vault: already initialized")
	// ErrInvalidPassword means the master password did not unwrap the DEK.
	ErrInvalidPassword = errors.New("vault: invalid password")
	// ErrEmptyPassword means the master password is empty.
	ErrEmptyPassword = errors.New("vault: password must not be empty")
	// ErrPasswordTooLong means the master password exceeds the supported length.
	ErrPasswordTooLong = errors.New("vault: password too long")
	// ErrBucketNotFound means the requested vault bucket does not exist.
	ErrBucketNotFound = errors.New("vault: bucket not found")
	// ErrInvalidBucketKey means a bucket name is empty or too long.
	ErrInvalidBucketKey = errors.New("vault: invalid bucket key")
	// ErrNilDestination means a decode target was nil.
	ErrNilDestination = errors.New("vault: nil destination")
	// ErrNilUpdate means an update callback was nil.
	ErrNilUpdate = errors.New("vault: nil update")
	// ErrInvalidKDF means the configured Argon2id parameters are invalid.
	ErrInvalidKDF = errors.New("vault: invalid kdf parameters")
	// ErrInvalidPath means the vault path is empty.
	ErrInvalidPath = errors.New("vault: invalid path")
	// ErrTooManyAttempts means password attempts are temporarily locked out.
	ErrTooManyAttempts = errors.New("vault: too many failed attempts")
	// ErrKeyringNotConfigured means no keyring was supplied.
	ErrKeyringNotConfigured = errors.New("vault: keyring not configured")
	// ErrKeyringUnavailable means the system keyring could not be used.
	ErrKeyringUnavailable = errors.New("vault: keyring unavailable")
	// ErrInvalidKeyringData means the keyring entry cannot decrypt this vault.
	ErrInvalidKeyringData = errors.New("vault: invalid keyring data")
	// ErrCorrupt means the vault file cannot be authenticated or decoded.
	ErrCorrupt = errors.New("vault: corrupt data")
	// ErrUnsupportedVersion means the vault format version is unknown.
	ErrUnsupportedVersion = errors.New("vault: unsupported version")
	// ErrFileTooLarge means the vault file exceeds the supported size limit.
	ErrFileTooLarge = errors.New("vault: file too large")
)

// Keyring stores the optional DEK entry used for passwordless unlock.
type Keyring interface {
	// Get returns the stored secret. It must return an error wrapping
	// os.ErrNotExist when no entry exists.
	Get(service, user string) ([]byte, error)
	// Set stores secret under service/user.
	Set(service, user string, secret []byte) error
	// Delete removes the entry. A missing entry may return os.ErrNotExist.
	Delete(service, user string) error
}

// Options configures a Vault.
type Options struct {
	// Path is the vault file location. The parent directory is created with
	// 0700 permissions and the vault file is written with 0600 permissions.
	Path string
	// Keyring optionally stores the DEK for passwordless unlock.
	Keyring Keyring
	// KDF controls Argon2id cost for newly created vaults. Zero uses defaults.
	KDF KDFParams
	// Now and Sleep are injectable for deterministic lockout tests.
	Now   func() time.Time
	Sleep func(ctx context.Context, d time.Duration) error
}

// Vault is a concurrency-safe encrypted JSON document store.
type Vault struct {
	opMu sync.Mutex
	mu   sync.RWMutex

	path    string
	keyring Keyring
	kdf     KDFParams
	now     func() time.Time
	sleep   func(ctx context.Context, d time.Duration) error

	header      fileHeader
	dek         []byte
	doc         *document
	unlocked    bool
	failures    int
	lockedUntil time.Time
}

// New creates a Vault handle. It does not read or create the vault file.
func New(opts Options) (*Vault, error) {
	if strings.TrimSpace(opts.Path) == "" {
		return nil, ErrInvalidPath
	}
	if opts.KDF == (KDFParams{}) {
		opts.KDF = DefaultKDFParams()
	}
	if err := opts.KDF.validate(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidKDF, err)
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Sleep == nil {
		opts.Sleep = sleepContext
	}

	return &Vault{
		path:    opts.Path,
		keyring: opts.Keyring,
		kdf:     opts.KDF,
		now:     opts.Now,
		sleep:   opts.Sleep,
	}, nil
}

// Path returns the vault file path.
func (v *Vault) Path() string {
	return v.path
}

// Initialized reports whether a vault file exists.
func (v *Vault) Initialized() (bool, error) {
	return v.anyFileExists()
}

func (v *Vault) anyFileExists() (bool, error) {
	for _, path := range v.candidatePaths() {
		info, err := os.Stat(path)
		switch {
		case err == nil:
			if info.IsDir() {
				return false, fmt.Errorf("vault: path is a directory: %s", path)
			}
			return true, nil
		case errors.Is(err, os.ErrNotExist):
		default:
			return false, fmt.Errorf("vault: stat: %w", err)
		}
	}

	return false, nil
}

// Create initializes a new vault and leaves it unlocked.
func (v *Vault) Create(ctx context.Context, password string) error {
	if err := validatePassword(password); err != nil {
		return err
	}

	v.opMu.Lock()
	defer v.opMu.Unlock()

	if err := ctx.Err(); err != nil {
		return err
	}
	exists, err := v.anyFileExists()
	if err != nil {
		return err
	}
	if exists {
		return ErrAlreadyInitialized
	}

	dek, err := newDEK()
	if err != nil {
		return err
	}
	defer zeroBytes(dek)

	id, err := newVaultID()
	if err != nil {
		return err
	}
	salt, wrapNonce, wrapped, err := wrapDEK(dek, password, v.kdf)
	if err != nil {
		return err
	}

	doc := newDocument()
	payloadNonce, ciphertext, err := sealDocument(dek, doc)
	if err != nil {
		return err
	}

	h := fileHeader{
		Version:      formatVersion,
		KDF:          kdfArgon2id,
		Params:       v.kdf,
		Salt:         salt,
		ID:           id,
		WrapNonce:    wrapNonce,
		PayloadNonce: payloadNonce,
	}
	copy(h.WrappedDEK[:], wrapped)

	if err := writeFileAtomic(v.path, encodeFile(h, ciphertext), false); err != nil {
		return err
	}

	v.mu.Lock()
	zeroBytes(v.dek)
	v.header = h
	v.dek = bytes.Clone(dek)
	v.doc = doc
	v.unlocked = true
	v.failures = 0
	v.lockedUntil = time.Time{}
	v.mu.Unlock()

	return nil
}

// Unlock decrypts the vault with the master password.
func (v *Vault) Unlock(ctx context.Context, password string) error {
	if err := validatePassword(password); err != nil {
		return err
	}

	delay, err := v.attemptUnlock(ctx, password)
	if delay > 0 {
		// The retry backoff must not hold opMu: doing so would block Lock(),
		// Update() and ChangePassword — including the automatic lock that is
		// itself a security control — for up to lockoutMax.
		if sleepErr := v.sleep(ctx, delay); sleepErr != nil {
			return sleepErr
		}
	}
	return err
}

// attemptUnlock performs one unlock attempt under opMu. On a failed password
// it returns the backoff delay the caller is expected to wait for *after*
// releasing the lock.
func (v *Vault) attemptUnlock(ctx context.Context, password string) (time.Duration, error) {
	v.opMu.Lock()
	defer v.opMu.Unlock()

	if err := ctx.Err(); err != nil {
		return 0, err
	}

	v.mu.RLock()
	if v.unlocked {
		v.mu.RUnlock()
		return 0, nil
	}
	now := v.now()
	lockedUntil := v.lockedUntil
	v.mu.RUnlock()

	if now.Before(lockedUntil) {
		return 0, fmt.Errorf("%w: retry in %s", ErrTooManyAttempts, lockedUntil.Sub(now).Round(time.Second))
	}

	h, dek, doc, err := v.loadWithPassword(password)
	if err != nil {
		if errors.Is(err, ErrInvalidPassword) {
			return v.recordFailure(), err
		}
		return 0, err
	}

	v.mu.Lock()
	zeroBytes(v.dek)
	v.header = h
	v.dek = dek
	v.doc = doc
	v.unlocked = true
	v.failures = 0
	v.lockedUntil = time.Time{}
	v.mu.Unlock()

	return 0, nil
}

// UnlockWithKeyring decrypts the vault using the DEK stored in the keyring.
func (v *Vault) UnlockWithKeyring(ctx context.Context) error {
	v.opMu.Lock()
	defer v.opMu.Unlock()

	if err := ctx.Err(); err != nil {
		return err
	}
	if v.keyring == nil {
		return ErrKeyringNotConfigured
	}

	v.mu.RLock()
	if v.unlocked {
		v.mu.RUnlock()
		return nil
	}
	v.mu.RUnlock()

	h, dek, doc, err := v.loadWithKeyring()
	if err != nil {
		return err
	}

	v.mu.Lock()
	zeroBytes(v.dek)
	v.header = h
	v.dek = dek
	v.doc = doc
	v.unlocked = true
	v.failures = 0
	v.lockedUntil = time.Time{}
	v.mu.Unlock()

	return nil
}

// EnableKeyring stores the current DEK in the configured keyring.
func (v *Vault) EnableKeyring(ctx context.Context) error {
	if v.keyring == nil {
		return ErrKeyringNotConfigured
	}

	v.opMu.Lock()
	defer v.opMu.Unlock()

	if err := ctx.Err(); err != nil {
		return err
	}

	v.mu.RLock()
	if !v.unlocked {
		v.mu.RUnlock()
		return ErrLocked
	}
	id := v.header.ID
	dek := bytes.Clone(v.dek)
	v.mu.RUnlock()
	defer zeroBytes(dek)

	if err := v.keyring.Set(ServiceName, keyringUser(id), dek); err != nil {
		return fmt.Errorf("%w: %w", ErrKeyringUnavailable, err)
	}

	return nil
}

// DisableKeyring removes the current DEK from the configured keyring.
func (v *Vault) DisableKeyring(ctx context.Context) error {
	if v.keyring == nil {
		return ErrKeyringNotConfigured
	}

	v.opMu.Lock()
	defer v.opMu.Unlock()

	if err := ctx.Err(); err != nil {
		return err
	}

	v.mu.RLock()
	unlocked := v.unlocked
	id := v.header.ID
	v.mu.RUnlock()

	if !unlocked {
		h, err := v.readHeader()
		if err != nil {
			return err
		}
		id = h.ID
	}

	if err := v.keyring.Delete(ServiceName, keyringUser(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: %w", ErrKeyringUnavailable, err)
	}

	return nil
}

// ChangePassword re-wraps the DEK with a new master password.
//
// The DEK and encrypted document are unchanged from a security standpoint;
// only the password wrapping and payload nonce are regenerated.
func (v *Vault) ChangePassword(ctx context.Context, oldPassword, newPassword string) error {
	if err := validatePassword(oldPassword); err != nil {
		return err
	}
	if err := validatePassword(newPassword); err != nil {
		return err
	}

	v.opMu.Lock()
	defer v.opMu.Unlock()

	if err := ctx.Err(); err != nil {
		return err
	}

	v.mu.RLock()
	if !v.unlocked {
		v.mu.RUnlock()
		return ErrLocked
	}
	oldHeader := v.header
	dek := bytes.Clone(v.dek)
	doc := cloneDocument(v.doc)
	v.mu.RUnlock()
	defer zeroBytes(dek)

	verify := make([]byte, keySize)
	defer zeroBytes(verify)
	if err := unwrapDEK(verify, oldPassword, oldHeader); err != nil {
		return err
	}
	if subtle.ConstantTimeCompare(verify, dek) != 1 {
		return ErrInvalidPassword
	}

	salt, err := newSalt()
	if err != nil {
		return err
	}
	wrapNonce, wrapped, err := rewrapDEK(dek, newPassword, oldHeader.Params, salt)
	if err != nil {
		return err
	}
	payloadNonce, ciphertext, err := sealDocument(dek, doc)
	if err != nil {
		return err
	}

	h := oldHeader
	h.Salt = salt
	h.WrapNonce = wrapNonce
	h.PayloadNonce = payloadNonce
	copy(h.WrappedDEK[:], wrapped)

	data := encodeFile(h, ciphertext)
	if err := writeFileAtomic(v.path, data, true); err != nil {
		return err
	}

	v.mu.Lock()
	v.header = h
	v.doc = doc
	v.failures = 0
	v.lockedUntil = time.Time{}
	v.mu.Unlock()

	// Re-encrypt the previous version with the new password as well, so the
	// backup does not remain readable with the old password. The backup holds
	// identical plaintext and nonce, so copying the same bytes is safe.
	if err := writeFileAtomic(v.path+".bak", data, false); err != nil {
		return fmt.Errorf("vault: refresh backup: %w", err)
	}

	return nil
}

// Lock clears the DEK and decrypted document from memory.
func (v *Vault) Lock() {
	v.opMu.Lock()
	defer v.opMu.Unlock()

	v.mu.Lock()
	defer v.mu.Unlock()

	zeroBytes(v.dek)
	v.dek = nil
	v.doc = nil
	v.header = fileHeader{}
	v.unlocked = false
}

// Update applies a read-modify-write transaction and persists it atomically.
func (v *Vault) Update(ctx context.Context, fn func(Tx) error) error {
	if fn == nil {
		return ErrNilUpdate
	}

	v.opMu.Lock()
	defer v.opMu.Unlock()

	if err := ctx.Err(); err != nil {
		return err
	}

	v.mu.RLock()
	if !v.unlocked {
		v.mu.RUnlock()
		return ErrLocked
	}
	header := v.header
	dek := bytes.Clone(v.dek)
	current := v.doc
	v.mu.RUnlock()
	defer zeroBytes(dek)

	tx := newTransaction(current)
	if err := fn(tx); err != nil {
		return err
	}
	if !tx.changed {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	nonce, ciphertext, err := sealDocument(dek, tx.doc)
	if err != nil {
		return err
	}
	header.PayloadNonce = nonce

	if err := writeFileAtomic(v.path, encodeFile(header, ciphertext), true); err != nil {
		return err
	}

	v.mu.Lock()
	v.doc = cloneDocument(tx.doc)
	v.header = header
	v.mu.Unlock()

	return nil
}

// Get decodes a bucket into dst.
func (v *Vault) Get(ctx context.Context, key string, dst any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validateBucketKey(key); err != nil {
		return err
	}
	if dst == nil {
		return ErrNilDestination
	}

	v.mu.RLock()
	if !v.unlocked {
		v.mu.RUnlock()
		return ErrLocked
	}
	raw, ok := v.doc.Buckets[key]
	if ok {
		raw = bytes.Clone(raw)
	}
	v.mu.RUnlock()

	if !ok {
		return ErrBucketNotFound
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("vault: decode bucket %q: %w", key, err)
	}

	return nil
}

// Put encodes value and stores it in a bucket.
func (v *Vault) Put(ctx context.Context, key string, value any) error {
	if err := validateBucketKey(key); err != nil {
		return err
	}

	return v.Update(ctx, func(tx Tx) error {
		return tx.Put(key, value)
	})
}

// Delete removes a bucket.
func (v *Vault) Delete(ctx context.Context, key string) error {
	if err := validateBucketKey(key); err != nil {
		return err
	}

	return v.Update(ctx, func(tx Tx) error {
		tx.Delete(key)
		return nil
	})
}

// Keys returns the bucket names in sorted order.
func (v *Vault) Keys(ctx context.Context) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	v.mu.RLock()
	defer v.mu.RUnlock()
	if !v.unlocked {
		return nil, ErrLocked
	}

	keys := make([]string, 0, len(v.doc.Buckets))
	for key := range v.doc.Buckets {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	return keys, nil
}

func (v *Vault) loadWithPassword(password string) (fileHeader, []byte, *document, error) {
	var firstErr error

	for i, path := range v.candidatePaths() {
		data, readErr := readFileLimited(path, maxFileSize)
		if readErr != nil {
			rememberError(&firstErr, i, readErr)
			if !retryable(readErr) {
				return fileHeader{}, nil, nil, readErr
			}
			continue
		}

		h, ciphertext, parseErr := parseFile(data)
		if parseErr != nil {
			rememberError(&firstErr, i, parseErr)
			if !retryable(parseErr) {
				return fileHeader{}, nil, nil, fmt.Errorf("%w (path=%q size=%d)", parseErr, path, len(data))
			}
			continue
		}

		dek := make([]byte, keySize)
		if unwrapErr := unwrapDEK(dek, password, h); unwrapErr != nil {
			zeroBytes(dek)
			rememberError(&firstErr, i, unwrapErr)
			if !retryable(unwrapErr) {
				return fileHeader{}, nil, nil, fmt.Errorf(
					"%w (path=%q size=%d kdf={time:%d memory:%d threads:%d} salt=%x)",
					unwrapErr, path, len(data), h.Params.Time, h.Params.Memory, h.Params.Threads, h.Salt)
			}
			continue
		}

		doc, openErr := openDocument(dek, h.PayloadNonce, ciphertext)
		if openErr != nil {
			zeroBytes(dek)
			rememberError(&firstErr, i, openErr)
			if !retryable(openErr) {
				return fileHeader{}, nil, nil, fmt.Errorf("%w (path=%q size=%d)", openErr, path, len(data))
			}
			continue
		}

		return h, dek, doc, nil
	}

	err := normalizeLoadError(firstErr)
	return fileHeader{}, nil, nil, fmt.Errorf("%w (paths=%v)", err, v.candidatePaths())
}

func (v *Vault) loadWithKeyring() (fileHeader, []byte, *document, error) {
	var firstErr error

	for i, path := range v.candidatePaths() {
		data, readErr := readFileLimited(path, maxFileSize)
		if readErr != nil {
			rememberError(&firstErr, i, readErr)
			if !retryable(readErr) {
				return fileHeader{}, nil, nil, readErr
			}
			continue
		}

		h, ciphertext, parseErr := parseFile(data)
		if parseErr != nil {
			rememberError(&firstErr, i, parseErr)
			if !retryable(parseErr) {
				return fileHeader{}, nil, nil, parseErr
			}
			continue
		}

		secret, keyringErr := v.keyring.Get(ServiceName, keyringUser(h.ID))
		if keyringErr != nil {
			return fileHeader{}, nil, nil, fmt.Errorf("%w: %w", ErrKeyringUnavailable, keyringErr)
		}
		if len(secret) != keySize {
			zeroBytes(secret)
			return fileHeader{}, nil, nil, ErrInvalidKeyringData
		}

		doc, openErr := openDocument(secret, h.PayloadNonce, ciphertext)
		if openErr != nil {
			zeroBytes(secret)
			rememberError(&firstErr, i, ErrInvalidKeyringData)
			if !retryable(openErr) {
				return fileHeader{}, nil, nil, ErrInvalidKeyringData
			}
			continue
		}

		dek := bytes.Clone(secret)
		zeroBytes(secret)

		return h, dek, doc, nil
	}

	return fileHeader{}, nil, nil, normalizeLoadError(firstErr)
}

func (v *Vault) readHeader() (fileHeader, error) {
	var firstErr error

	for i, path := range v.candidatePaths() {
		data, readErr := readFileLimited(path, maxFileSize)
		if readErr != nil {
			rememberError(&firstErr, i, readErr)
			if !retryable(readErr) {
				return fileHeader{}, readErr
			}
			continue
		}

		h, _, parseErr := parseFile(data)
		if parseErr != nil {
			rememberError(&firstErr, i, parseErr)
			if !retryable(parseErr) {
				return fileHeader{}, parseErr
			}
			continue
		}

		return h, nil
	}

	if errors.Is(firstErr, os.ErrNotExist) {
		return fileHeader{}, ErrNotInitialized
	}
	if firstErr == nil {
		return fileHeader{}, ErrCorrupt
	}
	return fileHeader{}, firstErr
}

func (v *Vault) candidatePaths() []string {
	return []string{v.path, v.path + ".bak"}
}

func rememberError(dst *error, index int, err error) {
	if index == 0 || *dst == nil || errors.Is(*dst, os.ErrNotExist) {
		*dst = err
	}
}

func normalizeLoadError(err error) error {
	if errors.Is(err, os.ErrNotExist) {
		return ErrNotInitialized
	}
	if err == nil {
		return ErrCorrupt
	}
	return err
}

func (v *Vault) recordFailure() time.Duration {
	v.mu.Lock()
	defer v.mu.Unlock()

	v.failures++
	if v.failures < lockoutThreshold {
		return 0
	}

	exp := v.failures - lockoutThreshold
	delay := lockoutMax
	if exp < 5 {
		delay = lockoutBase << exp
		if delay > lockoutMax {
			delay = lockoutMax
		}
	}
	v.lockedUntil = v.now().Add(delay)

	return delay
}

func keyringUser(id [vaultIDSize]byte) string {
	return "vault-" + hex.EncodeToString(id[:])
}

// ValidatePassword reports whether password is acceptable as a master
// password. Callers use it to reject invalid input before destructive work
// such as discarding an existing vault.
func ValidatePassword(password string) error {
	return validatePassword(password)
}

func validatePassword(password string) error {
	if password == "" {
		return ErrEmptyPassword
	}
	if len(password) > maxPasswordLen {
		return ErrPasswordTooLong
	}
	return nil
}

func retryable(err error) bool {
	return errors.Is(err, ErrCorrupt) ||
		errors.Is(err, ErrFileTooLarge) ||
		errors.Is(err, os.ErrNotExist)
}

func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
