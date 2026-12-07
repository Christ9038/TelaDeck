// Package files confines every user-supplied path to the allowed roots.
package files

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"teladeck/internal/config"
	"teladeck/internal/schema"
)

type Entry struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	Dir   bool   `json:"dir"`
	Size  int64  `json:"size"`
	Mtime int64  `json:"mtime"`
	Kind  string `json:"kind"`
}

func within(path, root string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// resolveLinks follows symlinks on the longest existing prefix of path.
func resolveLinks(path string) string {
	if r, err := filepath.EvalSymlinks(path); err == nil {
		return r
	}
	parent := filepath.Dir(path)
	if parent == path {
		return path
	}
	return filepath.Join(resolveLinks(parent), filepath.Base(path))
}

// Check returns the cleaned absolute path if it lies inside an allowed root.
// Symlinks placed inside a root (shared model folders) are checked by their own location.
func Check(c *config.Config, path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", schema.Errf("path must be absolute: %s", "路径必须是绝对路径：%s", path)
	}
	clean := filepath.Clean(path)
	for _, root := range c.AllowedRoots() {
		abs, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		if within(clean, abs) || within(resolveLinks(clean), resolveLinks(abs)) {
			return clean, nil
		}
	}
	return "", schema.Errf("path is outside the allowed directories: %s", "路径不在允许访问的目录内：%s", path)
}

var unsafe = regexp.MustCompile(`[^\p{L}\p{N}._-]+`)

// SafeName strips separators and ':' (tela reads ':' as a suffix delimiter).
func SafeName(name string) string {
	name = unsafe.ReplaceAllString(filepath.Base(name), "_")
	name = strings.TrimLeft(name, ".-")
	if r := []rune(name); len(r) > 80 {
		name = string(r[len(r)-80:])
	}
	if name == "" {
		return "file"
	}
	return name
}

// SaveUpload stores a stream under uploads/ with a unique, safe name.
func SaveUpload(c *config.Config, name string, r io.Reader) (Entry, error) {
	path := filepath.Join(c.Uploads(), config.RandomHex(4)+"_"+SafeName(name))
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return Entry{}, err
	}
	n, err := io.Copy(f, r)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(path)
		return Entry{}, err
	}
	return Entry{Name: filepath.Base(path), Path: path, Size: n, Kind: schema.MediaKind(path)}, nil
}

// List returns one directory level, directories first, newest files first.
func List(c *config.Config, dir string) ([]Entry, error) {
	dir, err := Check(c, dir)
	if err != nil {
		return nil, err
	}
	items, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := []Entry{}
	for _, it := range items {
		if strings.HasPrefix(it.Name(), ".") {
			continue
		}
		path := filepath.Join(dir, it.Name())
		st, err := os.Stat(path)
		if err != nil {
			continue
		}
		out = append(out, Entry{Name: it.Name(), Path: path, Dir: st.IsDir(), Size: st.Size(),
			Mtime: st.ModTime().Unix(), Kind: schema.MediaKind(path)})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir
		}
		return out[i].Mtime > out[j].Mtime
	})
	return out, nil
}
