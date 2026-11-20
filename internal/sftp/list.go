package sftp

import (
	"context"
	"sort"
	"strings"
)

// ListOptions narrows and orders one directory listing.
type ListOptions struct {
	Limit         int
	IncludeHidden bool
	Filter        string
	SortBy        string // name | size | mod_time
	Descending    bool
}

// List returns a bounded, sorted directory listing.
func List(ctx context.Context, fs FileSystem, dir string, opts ListOptions) ([]Entry, error) {
	if opts.Limit == 0 {
		opts.Limit = DefaultListLimit
	}
	entries, err := fs.ReadDir(ctx, dir, opts.Limit)
	if err != nil {
		return nil, err
	}

	filter := strings.ToLower(strings.TrimSpace(opts.Filter))
	filtered := make([]Entry, 0, len(entries))
	for _, entry := range entries {
		if !opts.IncludeHidden && strings.HasPrefix(entry.Name, ".") {
			continue
		}
		if filter != "" && !strings.Contains(strings.ToLower(entry.Name), filter) {
			continue
		}
		filtered = append(filtered, entry)
	}

	sort.SliceStable(filtered, func(i, j int) bool {
		less := lessEntry(filtered[i], filtered[j], opts.SortBy)
		if opts.Descending {
			return lessEntry(filtered[j], filtered[i], opts.SortBy)
		}
		return less
	})

	return filtered, nil
}

func lessEntry(a, b Entry, field string) bool {
	switch field {
	case "size":
		return a.Size < b.Size
	case "mod_time":
		return a.ModTime.Before(b.ModTime)
	default:
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	}
}
