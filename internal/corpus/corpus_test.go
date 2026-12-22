package corpus

import (
	"archive/tar"
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// The container, written the way the tool that packs the corpus writes it.
//
// **The tests need a container to open**, and the tool that writes them is
// private (the `sumimi-dev/testdata` repo), so the writing side lives here,
// in the tests. Two implementations of the format, and the published corpus
// is the one that proves they agree.
func seal(t *testing.T, master, plaintext []byte) []byte {
	t.Helper()
	nonce := make([]byte, 12)
	if _, err := rand.Read(nonce); err != nil {
		t.Fatalf("the nonce failed: %v", err)
	}
	header := make([]byte, 0, headerLength)
	header = append(header, Magic...)
	header = append(header, Version)
	header = append(header, nonce...)

	key, err := hkdf.Key(sha256.New, master, nonce, Info, 32)
	if err != nil {
		t.Fatalf("the key derivation failed: %v", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatalf("the cipher failed: %v", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatalf("the gcm failed: %v", err)
	}
	out := append([]byte(nil), header...)
	out = append(out, gcm.Seal(nil, nonce, plaintext, header)...)
	return out
}

func master(t *testing.T) []byte {
	t.Helper()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i * 7)
	}
	return key
}

func TestOpen(t *testing.T) {
	plaintext := []byte("the corpus, byte for byte")
	container := seal(t, master(t), plaintext)

	opened, err := open(master(t), container)
	if err != nil {
		t.Fatalf("the container did not open: %v", err)
	}
	if !bytes.Equal(opened, plaintext) {
		t.Fatalf("the plaintext came back different: %q", opened)
	}
}

func TestAnotherKeyDoesNotOpen(t *testing.T) {
	container := seal(t, master(t), []byte("the corpus"))
	other := master(t)
	other[0] ^= 0xff
	if _, err := open(other, container); err == nil {
		t.Fatal("another key opened the container")
	}
}

func TestTamperedBodyDoesNotOpen(t *testing.T) {
	container := seal(t, master(t), []byte("the corpus"))
	tampered := append([]byte(nil), container...)
	tampered[len(tampered)-1] ^= 0xff
	if _, err := open(master(t), tampered); err == nil {
		t.Fatal("a tampered container opened")
	}
}

func TestTamperedHeaderDoesNotOpen(t *testing.T) {
	container := seal(t, master(t), []byte("the corpus"))
	tampered := append([]byte(nil), container...)
	tampered[len(Magic)] = Version + 1
	if _, err := open(master(t), tampered); err == nil {
		t.Fatal("a tampered header opened")
	}
}

func TestNotOurs(t *testing.T) {
	container := seal(t, master(t), []byte("the corpus"))
	foreign := append([]byte(nil), container...)
	copy(foreign, "NOTOURS1")
	if _, err := open(master(t), foreign); err == nil {
		t.Fatal("a foreign container opened")
	}
}

func TestUntarRefusesToEscape(t *testing.T) {
	buffer := &bytes.Buffer{}
	writer := tar.NewWriter(buffer)
	body := []byte("out of bounds")
	if err := writer.WriteHeader(&tar.Header{Name: "../escape.txt", Size: int64(len(body)), Mode: 0o644}); err != nil {
		t.Fatalf("the header failed: %v", err)
	}
	if _, err := writer.Write(body); err != nil {
		t.Fatalf("the body failed: %v", err)
	}
	writer.Close()

	directory := t.TempDir()
	if err := untar(bytes.NewReader(buffer.Bytes()), directory); err == nil {
		t.Fatal("a tar that escapes the directory was unpacked")
	}
}

func TestVerifyCatchesAWrongHash(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "site", "website_event.parquet")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("the directory failed: %v", err)
	}
	if err := os.WriteFile(path, []byte("the data"), 0o644); err != nil {
		t.Fatalf("the file failed: %v", err)
	}
	manifest := Manifest{Sites: []Site{{
		WebsiteID: "site",
		File:      filepath.Join("site", "website_event.parquet"),
		Bytes:     8,
		SHA256:    fmt.Sprintf("%x", sha256.Sum256([]byte("the data"))),
	}}}
	if err := verify(manifest, directory); err != nil {
		t.Fatalf("the manifest did not match: %v", err)
	}

	manifest.Sites[0].SHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte("other data")))
	if err := verify(manifest, directory); err == nil {
		t.Fatal("a wrong hash passed")
	}
	manifest.Sites[0].SHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte("the data")))
	manifest.Sites[0].Bytes = 9
	if err := verify(manifest, directory); err == nil {
		t.Fatal("a wrong size passed")
	}
}
