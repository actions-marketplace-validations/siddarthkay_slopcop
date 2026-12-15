// Package cache remembers what a file's findings were, keyed by its contents.
//
// A monorepo re-scanned on every push spends nearly all its time re-reading
// files that did not change. Keying on the content hash rather than the path
// and mtime means the cache survives a fresh checkout, which is what CI always
// does, and cannot go stale when a rule changes because the rule set version is
// part of the key.
package cache

import (
	"encoding/gob"
	"os"
	"path/filepath"
	"sync"

	"github.com/cespare/xxhash/v2"

	"github.com/siddarthkay/slopcop/internal/finding"
)

// Key identifies one file's result. Everything that could change the answer is
// in it, so a hit is always safe to use.
type Key uint64

// Cache is a content-addressed store of per-file findings.
type Cache struct {
	path    string
	salt    uint64
	mu      sync.RWMutex
	entries map[Key][]finding.Finding
	// live is the subset touched this run. Anything else is dropped on save,
	// which keeps the file the size of the repository rather than the size of
	// its history.
	live map[Key]struct{}

	hits   int
	misses int
	dirty  bool
}

type stored struct {
	Salt    uint64
	Entries map[Key][]finding.Finding
}

// Open loads a cache from disk. A corrupt or unreadable cache is not an error:
// the worst case is that the scan does the work it would have done anyway.
func Open(path string, salt uint64) *Cache {
	c := &Cache{
		path:    path,
		salt:    salt,
		entries: map[Key][]finding.Finding{},
		live:    map[Key]struct{}{},
	}
	f, err := os.Open(path)
	if err != nil {
		return c
	}
	defer f.Close()

	var s stored
	if err := gob.NewDecoder(f).Decode(&s); err != nil || s.Salt != salt {
		return c
	}
	c.entries = s.Entries
	return c
}

// Disabled returns a cache that stores nothing, so callers need no nil checks.
func Disabled() *Cache { return &Cache{} }

// KeyFor hashes a path and its contents against the cache's salt.
func (c *Cache) KeyFor(path string, content []byte) Key {
	if c == nil || c.entries == nil {
		return 0
	}
	h := xxhash.New()
	var salt [8]byte
	for i := 0; i < 8; i++ {
		salt[i] = byte(c.salt >> (8 * i))
	}
	_, _ = h.Write(salt[:])
	_, _ = h.WriteString(path)
	_, _ = h.Write([]byte{0})
	_, _ = h.Write(content)
	return Key(h.Sum64())
}

// Get returns a cached result. The second value distinguishes "no findings"
// from "never seen", which matters: most files have no findings.
func (c *Cache) Get(k Key) ([]finding.Finding, bool) {
	if c == nil || c.entries == nil || k == 0 {
		return nil, false
	}
	c.mu.RLock()
	found, ok := c.entries[k]
	c.mu.RUnlock()
	if !ok {
		c.mu.Lock()
		c.misses++
		c.mu.Unlock()
		return nil, false
	}
	c.mu.Lock()
	c.live[k] = struct{}{}
	c.hits++
	c.mu.Unlock()
	return found, true
}

// Put records a result.
func (c *Cache) Put(k Key, findings []finding.Finding) {
	if c == nil || c.entries == nil || k == 0 {
		return
	}
	c.mu.Lock()
	c.entries[k] = findings
	c.live[k] = struct{}{}
	c.dirty = true
	c.mu.Unlock()
}

// Stats reports hits and misses for the run summary.
func (c *Cache) Stats() (hits, misses int) {
	if c == nil {
		return 0, 0
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.hits, c.misses
}

// Save writes the cache back, dropping anything this run did not touch. Failure
// is deliberately silent: a cache that cannot be written is a slower next run,
// not a broken this one.
func (c *Cache) Save() error {
	if c == nil || c.entries == nil || c.path == "" || !c.dirty {
		return nil
	}
	c.mu.Lock()
	for k := range c.entries {
		if _, ok := c.live[k]; !ok {
			delete(c.entries, k)
		}
	}
	snapshot := stored{Salt: c.salt, Entries: c.entries}
	c.mu.Unlock()

	if err := os.MkdirAll(filepath.Dir(c.path), 0o755); err != nil {
		return err
	}
	tmp := c.path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if err := gob.NewEncoder(f).Encode(snapshot); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, c.path)
}

// Salt combines everything outside a file's contents that could change its
// findings: the rule set, the tool version and the resolved config.
func Salt(parts ...string) uint64 {
	h := xxhash.New()
	for _, p := range parts {
		_, _ = h.WriteString(p)
		_, _ = h.Write([]byte{0})
	}
	return h.Sum64()
}

// DefaultPath is where a repository's cache lives. Inside the repo, so a
// container that mounts the workspace keeps it, and under a dot-directory so
// one .gitignore entry covers it.
func DefaultPath(root string) string {
	return filepath.Join(root, ".slopcop-cache", "findings.gob")
}
