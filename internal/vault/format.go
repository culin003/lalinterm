package vault

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/chacha20poly1305"
)

const (
	formatVersion   = 1
	kdfArgon2id     = 1
	documentVersion = 1

	saltSize       = 16
	vaultIDSize    = 16
	keySize        = 32
	nonceSize      = 24
	tagSize        = 16
	wrappedDEKSize = keySize + tagSize
	fileHeaderSize = 148

	maxFileSize    = 64 << 20
	maxPasswordLen = 1024

	// maxDocumentSize leaves room for the header and the AEAD tag so a document
	// accepted for writing can always be read back.
	maxDocumentSize = maxFileSize - fileHeaderSize - tagSize
)

var (
	fileMagic = [8]byte{'L', 'A', 'L', 'V', 'A', 'U', 'L', 'T'}

	dekAD     = []byte("lalinterm-vault-dek-v1")
	payloadAD = []byte("lalinterm-vault-payload-v1")
)

// KDFParams controls the Argon2id key derivation cost.
type KDFParams struct {
	Time    uint32 `json:"time"`
	Memory  uint32 `json:"memory_kib"`
	Threads uint8  `json:"threads"`
}

// DefaultKDFParams returns the production Argon2id parameters from the design.
func DefaultKDFParams() KDFParams {
	return KDFParams{
		Time:    3,
		Memory:  64 * 1024,
		Threads: 4,
	}
}

func (p KDFParams) validate() error {
	if p.Time == 0 || p.Time > 10 {
		return fmt.Errorf("time %d out of range", p.Time)
	}
	if p.Memory < 1024 || p.Memory > 1024*1024 {
		return fmt.Errorf("memory %d KiB out of range", p.Memory)
	}
	if p.Threads == 0 || p.Threads > 64 {
		return fmt.Errorf("threads %d out of range", p.Threads)
	}
	return nil
}

type fileHeader struct {
	Version      uint16
	KDF          uint8
	Params       KDFParams
	Salt         [saltSize]byte
	ID           [vaultIDSize]byte
	WrapNonce    [nonceSize]byte
	WrappedDEK   [wrappedDEKSize]byte
	PayloadNonce [nonceSize]byte
}

func encodeHeader(h fileHeader) []byte {
	buf := make([]byte, fileHeaderSize)

	copy(buf[0:8], fileMagic[:])
	binary.BigEndian.PutUint16(buf[8:10], h.Version)
	buf[10] = h.KDF
	binary.BigEndian.PutUint32(buf[11:15], h.Params.Time)
	binary.BigEndian.PutUint32(buf[15:19], h.Params.Memory)
	buf[19] = h.Params.Threads
	copy(buf[20:36], h.Salt[:])
	copy(buf[36:52], h.ID[:])
	copy(buf[52:76], h.WrapNonce[:])
	copy(buf[76:124], h.WrappedDEK[:])
	copy(buf[124:148], h.PayloadNonce[:])

	return buf
}

func parseFile(data []byte) (fileHeader, []byte, error) {
	var h fileHeader

	if len(data) < fileHeaderSize+tagSize {
		return h, nil, fmt.Errorf("%w: file too short", ErrCorrupt)
	}
	if !bytes.Equal(data[0:8], fileMagic[:]) {
		return h, nil, fmt.Errorf("%w: bad magic", ErrCorrupt)
	}

	h.Version = binary.BigEndian.Uint16(data[8:10])
	if h.Version != formatVersion {
		return h, nil, fmt.Errorf("%w: got %d, want %d", ErrUnsupportedVersion, h.Version, formatVersion)
	}

	h.KDF = data[10]
	if h.KDF != kdfArgon2id {
		return h, nil, fmt.Errorf("%w: unknown kdf %d", ErrUnsupportedVersion, h.KDF)
	}

	h.Params.Time = binary.BigEndian.Uint32(data[11:15])
	h.Params.Memory = binary.BigEndian.Uint32(data[15:19])
	h.Params.Threads = data[19]
	if err := h.Params.validate(); err != nil {
		return h, nil, fmt.Errorf("%w: invalid kdf: %w", ErrCorrupt, err)
	}

	copy(h.Salt[:], data[20:36])
	copy(h.ID[:], data[36:52])
	copy(h.WrapNonce[:], data[52:76])
	copy(h.WrappedDEK[:], data[76:124])
	copy(h.PayloadNonce[:], data[124:148])

	return h, data[fileHeaderSize:], nil
}

func encodeFile(h fileHeader, ciphertext []byte) []byte {
	data := make([]byte, 0, fileHeaderSize+len(ciphertext))
	data = append(data, encodeHeader(h)...)
	data = append(data, ciphertext...)
	return data
}

func deriveKEK(password string, salt [saltSize]byte, params KDFParams) []byte {
	raw := []byte(password)
	defer zeroBytes(raw)

	return argon2.IDKey(raw, salt[:], params.Time, params.Memory, params.Threads, keySize)
}

func wrapDEK(dek []byte, password string, params KDFParams) ([saltSize]byte, [nonceSize]byte, []byte, error) {
	var nonce [nonceSize]byte

	salt, err := newSalt()
	if err != nil {
		return salt, nonce, nil, err
	}
	if _, err := rand.Read(nonce[:]); err != nil {
		return salt, nonce, nil, fmt.Errorf("vault: nonce: %w", err)
	}

	kek := deriveKEK(password, salt, params)
	defer zeroBytes(kek)

	wrapped, err := sealWithKey(kek, nonce, dek, dekAD)
	if err != nil {
		return salt, nonce, nil, err
	}

	return salt, nonce, wrapped, nil
}

func rewrapDEK(dek []byte, password string, params KDFParams, salt [saltSize]byte) ([nonceSize]byte, []byte, error) {
	var nonce [nonceSize]byte

	if _, err := rand.Read(nonce[:]); err != nil {
		return nonce, nil, fmt.Errorf("vault: nonce: %w", err)
	}

	kek := deriveKEK(password, salt, params)
	defer zeroBytes(kek)

	wrapped, err := sealWithKey(kek, nonce, dek, dekAD)
	if err != nil {
		return nonce, nil, err
	}

	return nonce, wrapped, nil
}

func unwrapDEK(dek []byte, password string, h fileHeader) error {
	kek := deriveKEK(password, h.Salt, h.Params)
	defer zeroBytes(kek)

	plain, err := openWithKey(kek, h.WrapNonce, h.WrappedDEK[:], dekAD)
	if err != nil {
		return ErrInvalidPassword
	}
	defer zeroBytes(plain)

	if len(plain) != keySize {
		return fmt.Errorf("%w: wrapped key length %d", ErrCorrupt, len(plain))
	}
	copy(dek, plain)

	return nil
}

func sealDocument(dek []byte, doc *document) ([nonceSize]byte, []byte, error) {
	return sealDocumentLimited(dek, doc, maxDocumentSize)
}

func sealDocumentLimited(dek []byte, doc *document, limit int) ([nonceSize]byte, []byte, error) {
	var nonce [nonceSize]byte

	plain, err := json.Marshal(doc)
	if err != nil {
		return nonce, nil, fmt.Errorf("vault: encode document: %w", err)
	}
	defer zeroBytes(plain)

	if len(plain) > limit {
		return nonce, nil, fmt.Errorf("%w: document size %d exceeds %d", ErrFileTooLarge, len(plain), limit)
	}

	if _, err := rand.Read(nonce[:]); err != nil {
		return nonce, nil, fmt.Errorf("vault: payload nonce: %w", err)
	}

	ciphertext, err := sealWithKey(dek, nonce, plain, payloadAD)
	if err != nil {
		return nonce, nil, err
	}

	return nonce, ciphertext, nil
}

func openDocument(dek []byte, nonce [nonceSize]byte, ciphertext []byte) (*document, error) {
	plain, err := openWithKey(dek, nonce, ciphertext, payloadAD)
	if err != nil {
		return nil, fmt.Errorf("%w: payload authentication failed", ErrCorrupt)
	}
	defer zeroBytes(plain)

	var doc document
	if err := json.Unmarshal(plain, &doc); err != nil {
		return nil, fmt.Errorf("%w: decode document: %w", ErrCorrupt, err)
	}
	if doc.Version != documentVersion {
		return nil, fmt.Errorf("%w: document version %d", ErrUnsupportedVersion, doc.Version)
	}
	if doc.Buckets == nil {
		doc.Buckets = make(map[string]json.RawMessage)
	}

	return &doc, nil
}

func sealWithKey(key []byte, nonce [nonceSize]byte, plaintext, ad []byte) ([]byte, error) {
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, fmt.Errorf("vault: cipher: %w", err)
	}

	return aead.Seal(nil, nonce[:], plaintext, ad), nil
}

func openWithKey(key []byte, nonce [nonceSize]byte, ciphertext, ad []byte) ([]byte, error) {
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, fmt.Errorf("vault: cipher: %w", err)
	}

	return aead.Open(nil, nonce[:], ciphertext, ad)
}

func newDEK() ([]byte, error) {
	dek := make([]byte, keySize)
	if _, err := rand.Read(dek); err != nil {
		return nil, fmt.Errorf("vault: generate dek: %w", err)
	}
	return dek, nil
}

func newVaultID() ([vaultIDSize]byte, error) {
	var id [vaultIDSize]byte
	if _, err := rand.Read(id[:]); err != nil {
		return id, fmt.Errorf("vault: generate id: %w", err)
	}
	return id, nil
}

func newSalt() ([saltSize]byte, error) {
	var salt [saltSize]byte
	if _, err := rand.Read(salt[:]); err != nil {
		return salt, fmt.Errorf("vault: generate salt: %w", err)
	}
	return salt, nil
}

func readFileLimited(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path) //nolint:gosec // readFileLimited opens the vault path chosen by the caller.
	if err != nil {
		return nil, err
	}
	defer f.Close() //nolint:errcheck // read-only file

	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > limit {
		return nil, fmt.Errorf("%w: size %d exceeds %d", ErrFileTooLarge, info.Size(), limit)
	}

	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w: size exceeds %d", ErrFileTooLarge, limit)
	}

	return data, nil
}

func zeroBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
