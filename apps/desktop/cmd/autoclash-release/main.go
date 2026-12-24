// Command autoclash-release signs a finished installer with an offline key.
// It is a maintainer tool and is never bundled with the application.
package main

import (
	"autoclash/apps/desktop/internal/release"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func require(ok bool, msg string) {
	if !ok {
		fmt.Fprintln(os.Stderr, msg)
		os.Exit(1)
	}
}
func main() {
	keyPath := flag.String("key", "", "offline key file outside the repository, or - for a piped base64 seed")
	generate := flag.Bool("generate", false, "create a new key file without overwriting an existing key")
	version := flag.String("version", "", "release version")
	build := flag.Int("build", 0, "monotone release build number")
	dir := flag.String("dir", "", "directory containing the finished installer")
	verify := flag.String("verify-public", "", "verify an offline-signed release using only the pinned public key")
	flag.Parse()
	if *verify != "" {
		pub, err := base64.StdEncoding.DecodeString(*verify)
		require(err == nil && len(pub) == ed25519.PublicKeySize && *dir != "" && *version != "" && *build > 0, "invalid verification parameters")
		raw, err := os.ReadFile(filepath.Join(*dir, "manifest.json"))
		require(err == nil, "missing signed manifest")
		m, err := release.Verify(raw, ed25519.PublicKey(pub), time.Now().UTC())
		require(err == nil && m.Version == *version && m.Build == *build, "release identity, signature or expiry invalid")
		file, err := os.Open(filepath.Join(*dir, m.Name()))
		require(err == nil, "missing installer")
		match := m.Matches(file)
		file.Close()
		require(match, "installer does not match signed manifest")
		return
	}
	require(*keyPath != "", "key path required")
	if *generate {
		require(*keyPath != "-", "cannot generate into a pipe")
		seed := make([]byte, ed25519.SeedSize)
		rand.Read(seed)
		f, err := os.OpenFile(*keyPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		require(err == nil, "cannot create key")
		_, err = f.WriteString(base64.StdEncoding.EncodeToString(seed))
		require(f.Close() == nil && err == nil, "cannot save key")
		clear(seed)
	}
	var raw []byte
	var err error
	if *keyPath == "-" {
		raw, err = io.ReadAll(io.LimitReader(os.Stdin, 129))
		require(len(raw) <= 128, "invalid key length")
	} else {
		raw, err = os.ReadFile(*keyPath)
	}
	require(err == nil, "cannot load key")
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	clear(raw)
	require(err == nil && len(seed) == ed25519.SeedSize, "invalid key")
	key := ed25519.NewKeyFromSeed(seed)
	clear(seed)
	defer clear(key)
	fmt.Println(base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)))
	if *generate || *dir == "" {
		return
	}
	now := time.Now().UTC()
	m := release.Manifest{Version: *version, Build: *build, Platform: "windows-x64", Expires: now.Add(30 * 24 * time.Hour)}
	require(filepath.Base(m.Name()) == m.Name(), "invalid version")
	file, err := os.Open(filepath.Join(*dir, m.Name()))
	require(err == nil, "installer not found")
	m.SHA256, m.Size, err = release.Digest(file)
	file.Close()
	require(err == nil, "cannot read installer")
	signed, err := release.Sign(m, key, now)
	require(err == nil, "cannot sign manifest")
	require(os.WriteFile(filepath.Join(*dir, "manifest.json"), signed, 0644) == nil, "cannot write manifest")
}
