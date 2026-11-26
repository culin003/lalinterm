package sftp

import (
	"context"
	"fmt"
)

const (
	maxRemoveDepth = 64
	maxRemoveFiles = 100_000
)

// RemoveAll deletes a file or a directory tree, with hard limits to avoid
// unbounded recursion on hostile remote output.
func RemoveAll(ctx context.Context, fs FileSystem, name string) error {
	entry, err := fs.Stat(ctx, name)
	if err != nil {
		return err
	}
	remaining := maxRemoveFiles
	var remove func(Entry, int) error
	remove = func(current Entry, depth int) error {
		if depth > maxRemoveDepth || remaining <= 0 {
			return fmt.Errorf("%w: too many files or deep recursion", ErrLimit)
		}
		remaining--
		if err := ctx.Err(); err != nil {
			return err
		}
		if current.IsDir {
			children, err := fs.ReadDir(ctx, current.Path, MaxListLimit)
			if err != nil {
				return err
			}
			for _, child := range children {
				if err := remove(child, depth+1); err != nil {
					return err
				}
			}
		}
		return fs.Remove(ctx, current.Path)
	}
	return remove(entry, 0)
}
