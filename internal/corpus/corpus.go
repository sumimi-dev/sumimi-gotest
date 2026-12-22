// Package corpus fetches the real data the measurements run on.
//
// **What it is** — a real umami (v2.20.2) PostgreSQL snapshot, converted to
// the sumimi shape and published, encrypted, on the release of this repo.
// The ciphertext is public; the key is not. The key comes in through the
// environment, so the job that runs the measurement hands it over and never
// writes it down.
//
// **Why the tool does this** — the corpus is the *history* a measurement is
// taken on, and preparing the machine being measured is what this tool is
// for: it starts the server, it seeds the history, it takes the reading. The
// history that matters is a real one, and a real one is a download.
//
// **The standard library only** — the machine being measured is usually a
// plain VPS, and this binary is the only thing that goes on it. The
// container is AES-256-GCM (`crypto/aes`, `crypto/cipher`) and the key is
// derived with HKDF-SHA256 (`crypto/hkdf`) — all in the standard library.
//
// **A second implementation** — the format is also implemented by the tool
// that packs the corpus (the private `sumimi-dev/corpus` repo). Two
// implementations, one format: if the two disagree, the format is wrong, and
// the corpus is not worth measuring on.
package corpus

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Magic: the eight bytes every container of ours starts with.
const Magic = "SUMIMI01"

// Version: the container's version. It is authenticated, so a reader that
// does not know this version cannot open the file.
const Version byte = 1

// Info: the HKDF label.
const Info = "sumimi-corpus"

// headerLength: the magic, the version and the nonce.
const headerLength = len(Magic) + 1 + 12

// The default places.
const (
	// DefaultRepo: the repo the corpus is published on.
	DefaultRepo = "sumimi-dev/sumimi-gotest"
	// DefaultKeyEnv: the environment variable the master key comes in.
	DefaultKeyEnv = "SUMIMI_CORPUS_KEY"
)

// Options: what to fetch and where to put it.
type Options struct {
	// The version of the corpus: "v1".
	Version string
	// The directory the corpus goes into.
	Out string
	// The repo the release is on.
	Repo string
	// Where the assets are, when they are not on the release. A mirror, a
	// local server — anything that serves the two files by name. Empty means
	// the release on GitHub.
	Base string
	// The environment variable the master key comes in.
	KeyEnv string
	// The master key itself, when it does not come from the environment.
	Key string
}

// Result: what was fetched.
type Result struct {
	// The directory the corpus is in — the version's directory inside Out.
	Directory string
	// The manifest.
	Manifest Manifest
	// The bytes downloaded.
	Bytes int64
}

// Manifest: what the corpus says about itself. It travels in the clear, so
// anybody can read the shape of the data without the key.
type Manifest struct {
	Corpus      string   `json:"corpus"`
	GeneratedAt string   `json:"generated_at"`
	Source      Source   `json:"source"`
	Totals      Totals   `json:"totals"`
	Schema      []string `json:"schema"`
	Sites       []Site   `json:"sites"`
}

// Source: where the data came from.
type Source struct {
	What     string `json:"what"`
	ColdTier string `json:"cold_tier"`
	Table    string `json:"table"`
	Shape    string `json:"shape"`
}

// Totals: the whole corpus in a few numbers.
type Totals struct {
	Sites int    `json:"sites"`
	Rows  int64  `json:"rows"`
	Bytes int64  `json:"bytes"`
	From  string `json:"from"`
	To    string `json:"to"`
}

// Site: one website's rows.
type Site struct {
	WebsiteID string `json:"website_id"`
	Name      string `json:"name"`
	Domain    string `json:"domain"`
	Table     string `json:"table"`
	File      string `json:"file"`
	Rows      int64  `json:"rows"`
	From      string `json:"from"`
	To        string `json:"to"`
	Bytes     int64  `json:"bytes"`
	SHA256    string `json:"sha256"`
}

// Fetch: download the corpus, open it, unpack it, and check it.
//
// **The key is needed before anything is downloaded** — there is no point in
// pulling 160 megabytes that cannot be opened.
func Fetch(ctx context.Context, options Options) (*Result, error) {
	if options.Version == "" {
		options.Version = "v1"
	}
	if options.Out == "" {
		options.Out = "corpus"
	}
	if options.Repo == "" {
		options.Repo = DefaultRepo
	}
	if options.KeyEnv == "" {
		options.KeyEnv = DefaultKeyEnv
	}

	master, err := masterKey(options)
	if err != nil {
		return nil, err
	}

	manifestName := fmt.Sprintf("sumimi-corpus-%s.manifest.json", options.Version)
	assetName := fmt.Sprintf("sumimi-corpus-%s.tar.enc", options.Version)

	manifestRaw, err := download(ctx, options, manifestName)
	if err != nil {
		return nil, fmt.Errorf("the manifest: %w", err)
	}
	var manifest Manifest
	if err := json.Unmarshal(manifestRaw, &manifest); err != nil {
		return nil, fmt.Errorf("the manifest is not JSON: %w", err)
	}

	container, err := download(ctx, options, assetName)
	if err != nil {
		return nil, fmt.Errorf("the corpus: %w", err)
	}

	plaintext, err := open(master, container)
	if err != nil {
		return nil, err
	}
	// The container is 160 megabytes; it does not need to stay in memory.
	container = nil

	version := manifest.Corpus
	if version == "" {
		version = options.Version
	}
	// **The tar carries its own version directory** — the archive says which
	// version it is, so it goes into the output as it is, and the version's
	// directory inside it is where the corpus is.
	if err := os.MkdirAll(options.Out, 0o755); err != nil {
		return nil, err
	}
	if err := untar(bytes.NewReader(plaintext), options.Out); err != nil {
		return nil, err
	}
	directory := filepath.Join(options.Out, version)

	// **The check** — every file against the manifest: the bytes and the
	// hash. A corpus that does not match its own manifest is not a corpus.
	if err := verify(manifest, directory); err != nil {
		return nil, err
	}

	return &Result{Directory: directory, Manifest: manifest, Bytes: int64(len(plaintext))}, nil
}

// masterKey: the key, from the flag or from the environment.
func masterKey(options Options) ([]byte, error) {
	text := options.Key
	if text == "" {
		value, ok := os.LookupEnv(options.KeyEnv)
		if !ok || value == "" {
			return nil, fmt.Errorf("the master key: %s is not set", options.KeyEnv)
		}
		text = value
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(text))
	if err != nil {
		return nil, fmt.Errorf("the master key is not base64: %w", err)
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("the master key is %d bytes, it must be 32", len(key))
	}
	return key, nil
}

// open: the container back to the tar.
//
// **The container is held in memory** — GCM opens the whole ciphertext at
// once, there is no streaming form of it in the standard library. 160
// megabytes is the price of opening it.
func open(master, container []byte) ([]byte, error) {
	if len(container) < headerLength+16 {
		return nil, fmt.Errorf("the container is %d bytes, too short to be ours", len(container))
	}
	if string(container[:len(Magic)]) != Magic {
		return nil, fmt.Errorf("the magic is %q, not ours", string(container[:len(Magic)]))
	}
	version := container[len(Magic)]
	if version != Version {
		return nil, fmt.Errorf("the container version is %d, this reader knows %d", version, Version)
	}
	nonce := container[len(Magic)+1 : headerLength]
	header := container[:headerLength]

	key, err := hkdf.Key(sha256.New, master, nonce, Info, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	plaintext, err := gcm.Open(nil, nonce, container[headerLength:], header)
	if err != nil {
		return nil, fmt.Errorf("the container does not open: %w", err)
	}
	return plaintext, nil
}

// untar: the tar into the directory.
//
// **The names are checked** — a tar that wants to write outside the
// directory does not get to.
func untar(reader io.Reader, directory string) error {
	archive := tar.NewReader(reader)
	for {
		header, err := archive.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("the tar: %w", err)
		}
		name := filepath.Clean(header.Name)
		if filepath.IsAbs(name) || strings.HasPrefix(name, "..") {
			return fmt.Errorf("the tar wants to write %q, outside the directory", header.Name)
		}
		path := filepath.Join(directory, name)
		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(path, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return err
			}
			file, err := os.Create(path)
			if err != nil {
				return err
			}
			if _, err := io.Copy(file, archive); err != nil {
				file.Close()
				return err
			}
			file.Close()
		}
	}
}

// verify: every file against the manifest — the bytes and the hash.
func verify(manifest Manifest, directory string) error {
	for _, site := range manifest.Sites {
		path := filepath.Join(directory, site.File)
		info, err := os.Stat(path)
		if err != nil {
			return fmt.Errorf("%s: %w", site.WebsiteID, err)
		}
		if info.Size() != site.Bytes {
			return fmt.Errorf("%s: %d bytes, the manifest says %d", site.WebsiteID, info.Size(), site.Bytes)
		}
		sum, err := hashFile(path)
		if err != nil {
			return err
		}
		if sum != site.SHA256 {
			return fmt.Errorf("%s: the hash is %s, the manifest says %s", site.WebsiteID, sum, site.SHA256)
		}
	}
	return nil
}

// hashFile: the sha256 of a file.
func hashFile(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", digest.Sum(nil)), nil
}

// download: the bytes of one asset of the release.
//
// **Two ways** — the browser's download URL first, and the API's asset
// endpoint second. The two are different machines: the web one is the front
// door of github.com, the API one is api.github.com, and a network that
// cannot reach the first can still reach the second. A machine that cannot
// reach either cannot get the corpus, and the tool says so.
//
// **A base means one way** — when the assets are somewhere else (a mirror, a
// local server), that is where they are fetched from, and there is nothing to
// fall back to.
//
// **The release assets answer slowly** — half a minute to the first byte has
// been seen, and a slow link makes the whole thing take twenty minutes.
func download(ctx context.Context, options Options, name string) ([]byte, error) {
	if options.Base != "" {
		url := fmt.Sprintf("%s/%s", strings.TrimSuffix(options.Base, "/"), name)
		return fetch(ctx, url, "")
	}
	url := fmt.Sprintf("https://github.com/%s/releases/download/corpus-%s/%s", options.Repo, options.Version, name)
	bytes, err := fetch(ctx, url, "")
	if err == nil {
		return bytes, nil
	}
	asset, lookupErr := assetID(ctx, options.Repo, options.Version, name)
	if lookupErr != nil {
		return nil, fmt.Errorf("%s (%w), and the API says: %w", url, err, lookupErr)
	}
	apiURL := fmt.Sprintf("https://api.github.com/repos/%s/releases/assets/%d", options.Repo, asset)
	bytes, apiErr := fetch(ctx, apiURL, "application/octet-stream")
	if apiErr != nil {
		return nil, fmt.Errorf("%s (%w), and the API says: %w", url, err, apiErr)
	}
	return bytes, nil
}

// fetch: the bytes at a URL.
//
// **Thirty minutes** — the corpus is 160 megabytes. On a good link that is
// a minute; on a slow one (measured: 130 KB/s from a laptop) it is twenty
// minutes, and a timeout that cuts it off turns a slow answer into no
// answer.
func fetch(ctx context.Context, url, accept string) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if accept != "" {
		request.Header.Set("Accept", accept)
	}
	client := &http.Client{Timeout: 30 * time.Minute}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, response.Status)
	}
	return io.ReadAll(response.Body)
}

// assetID: the id of one asset of the release, from the API.
func assetID(ctx context.Context, repo, version, name string) (int64, error) {
	url := fmt.Sprintf("https://api.github.com/repos/%s/releases/tags/corpus-%s", repo, version)
	raw, err := fetch(ctx, url, "application/vnd.github+json")
	if err != nil {
		return 0, err
	}
	var release struct {
		Assets []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(raw, &release); err != nil {
		return 0, err
	}
	for _, asset := range release.Assets {
		if asset.Name == name {
			return asset.ID, nil
		}
	}
	return 0, fmt.Errorf("the release has no asset called %s", name)
}
