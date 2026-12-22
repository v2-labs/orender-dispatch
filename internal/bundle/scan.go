package bundle

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"
)

// hashChunkSize is the most that hashing reads at once, so that memory stays bounded whatever
// the size of a file.
const hashChunkSize = 1 << 20

// ScanFiles lists every file of fsys outside the ignored directories, sorted by path, with its
// size and SHA-256. It never opens an ignored directory (FR-024). A symbolic link is followed
// to a file; anything else that is not a regular file is an error.
func ScanFiles(fsys fs.FS) ([]FileEntry, error) {
	entries, unreadable, err := scanFiles(fsys)
	if err != nil {
		return nil, err
	}
	if len(unreadable) > 0 {
		return nil, fmt.Errorf("bundle: %q is not a valid path name (it is not UTF-8, or has an empty or dot component) and cannot be read", unreadable[0])
	}
	return entries, nil
}

// scanFiles is ScanFiles that sets aside the files whose names fs.ValidPath refuses, such as a
// name that is not valid UTF-8: an fs.FS cannot open them. They are returned, sorted, in
// unreadable, and are not hashed.
func scanFiles(fsys fs.FS) (entries []FileEntry, unreadable []string, err error) {
	paths, err := listFiles(fsys)
	if err != nil {
		return nil, nil, err
	}
	entries = make([]FileEntry, 0, len(paths))
	for _, path := range paths {
		if !fs.ValidPath(path) {
			unreadable = append(unreadable, path)
			continue
		}
		size, digest, err := hashFile(fsys, path)
		if err != nil {
			return nil, nil, err
		}
		entries = append(entries, FileEntry{Path: path, Size: size, SHA256: digest})
	}
	return entries, unreadable, nil
}

// listFiles returns the paths of the files of fsys outside the ignored directories, sorted. An
// ignored directory is skipped where it is met, at the root, and never read.
func listFiles(fsys fs.FS) ([]string, error) {
	var paths []string
	err := fs.WalkDir(fsys, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == "." {
			return nil
		}
		if entry.IsDir() {
			if isIgnoredDir(path) {
				return fs.SkipDir
			}
			return nil
		}
		if fs.ValidPath(path) {
			if err := requireFile(fsys, path, entry); err != nil {
				return err
			}
		}
		paths = append(paths, path)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("bundle: scanning the bundle: %w", err)
	}
	slices.SortFunc(paths, strings.Compare)
	return paths, nil
}

// requireFile accepts a regular file, or a symbolic link that leads to one.
func requireFile(fsys fs.FS, path string, entry fs.DirEntry) error {
	if entry.Type().IsRegular() {
		return nil
	}
	if entry.Type()&fs.ModeSymlink != 0 {
		info, err := fs.Stat(fsys, path)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if info.Mode().IsRegular() {
			return nil
		}
	}
	return fmt.Errorf("%s is neither a regular file nor a link to one", path)
}

// hashFile returns the size and SHA-256 of the file at path.
func hashFile(fsys fs.FS, path string) (size int64, digest string, err error) {
	file, err := fsys.Open(path)
	if err != nil {
		return 0, "", fmt.Errorf("bundle: opening %s: %w", path, err)
	}
	defer file.Close()
	size, digest, err = hashReader(file)
	if err != nil {
		return 0, "", fmt.Errorf("bundle: reading %s: %w", path, err)
	}
	return size, digest, nil
}

// hashReader reads r to its end in chunks of at most hashChunkSize and returns the number of
// bytes and their SHA-256 as lower-case hexadecimal.
func hashReader(r io.Reader) (size int64, digest string, err error) {
	hash := sha256.New()
	// The wrapper hides any WriteTo of r, which would choose its own chunk size.
	size, err = io.CopyBuffer(hash, struct{ io.Reader }{r}, make([]byte, hashChunkSize))
	if err != nil {
		return size, "", err
	}
	return size, hex.EncodeToString(hash.Sum(nil)), nil
}
