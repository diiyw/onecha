package chat

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type gitChange struct {
	filePatch
	original os.FileInfo
	digest   [sha256.Size]byte
	staged   string
}

var (
	gitMailHeader = regexp.MustCompile("^From (?:[0-9a-f]{40}|[0-9a-f]{64}) Mon Sep 17 00:00:00 2001\n")
	gitMailFooter = regexp.MustCompile("\n-- \n[0-9][0-9A-Za-z.() -]*\n*$")
)

func gitChanges(diff string) ([]gitChange, error) {
	// Accept a single plain-text git format-patch message, including the
	// default Git version signature. Never ignore trailing patch sections.
	if gitMailHeader.MatchString(diff) {
		i := strings.Index(diff, "\ndiff --git ")
		if i < 0 {
			return nil, fmt.Errorf("邮件中缺少 Git 补丁")
		}
		diff = diff[i+1:]
		if footer := gitMailFooter.FindStringIndex(diff); footer != nil {
			diff = diff[:footer[0]+1]
		}
	}
	var changes []gitChange
	seen := make(map[string]bool)
	for diff != "" {
		// A hunk line always has a prefix, even if its text is "diff --git ...".
		end := len(diff)
		if i := strings.Index(diff, "\ndiff --git "); i >= 0 {
			end = i + 1
		}
		patch, err := parseFilePatch(diff[:end])
		if err != nil {
			return nil, err
		}
		if seen[patch.source] || seen[patch.target] {
			return nil, fmt.Errorf("补丁路径重复：%s %s", patch.source, patch.target)
		}
		if patch.source != "" {
			seen[patch.source] = true
		}
		if patch.target != "" {
			seen[patch.target] = true
		}
		changes = append(changes, gitChange{filePatch: patch})
		diff = diff[end:]
	}
	return changes, nil
}

func (c *gitChange) result() string {
	switch {
	case c.target == "":
		return "已删除 " + filepath.ToSlash(c.source)
	case c.source != "" && c.target != c.source:
		return fileMovedPrefix + filepath.ToSlash(c.target)
	default:
		return fileSavedPrefix + filepath.ToSlash(c.target)
	}
}

func (c *gitChange) pureRename() bool {
	return c.source != "" && c.target != "" && c.source != c.target && c.hunks == ""
}

// Reject symlinked directories too, so two different patch paths cannot
// silently refer to the same entry.
func checkPatchParent(root *os.Root, name string) error {
	for dir := filepath.Dir(name); dir != "."; dir = filepath.Dir(dir) {
		info, err := root.Lstat(dir)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("父目录无效：%s", dir)
		}
	}
	return nil
}

func (c *gitChange) check(root *os.Root) error {
	if c.source != "" {
		if err := checkPatchParent(root, c.source); err != nil {
			return err
		}
		if c.original == nil {
			info, err := rootFileInfo(root, c.source)
			if err != nil {
				return err
			}
			if info == nil {
				return appError("workspace.missing")
			}
			c.original = info
		} else if err := checkRootFile(root, c.source, c.original); err != nil {
			return err
		}
	}
	if c.target != "" && c.target != c.source {
		if err := checkPatchParent(root, c.target); err != nil {
			return err
		}
		info, err := rootFileInfo(root, c.target)
		if err != nil {
			return err
		}
		if info != nil {
			return appError("workspace.exists")
		}
	}
	return nil
}

func (c *gitChange) fileError(err error) error {
	if c.source != "" && c.target != "" && c.source != c.target {
		return fmt.Errorf("%s → %s：%w", c.source, c.target, err)
	}
	// Either path identifies an edit. Only one is set for adds and deletes.
	if c.source != "" {
		return fmt.Errorf("%s：%w", c.source, err)
	}
	return fmt.Errorf("%s：%w", c.target, err)
}

// Dry-run the entire patch before approval. Re-read one file at a time when
// staging to bound memory even for small edits to many large files.
func (c *gitChange) prepare(root *os.Root, dryRun bool) error {
	if err := c.check(root); err != nil || c.pureRename() {
		return err
	}
	var source string
	if c.source != "" {
		var err error
		source, err = readPatchSource(root, c.source)
		if err != nil {
			return err
		}
		digest := sha256.Sum256([]byte(source))
		if dryRun {
			c.digest = digest
		} else if digest != c.digest {
			return appError("workspace.changed")
		}
	}
	updated, err := applyHunks(source, c.hunks)
	if err != nil {
		return err
	}
	if c.target == "" {
		if updated != "" {
			return fmt.Errorf("删除文件的补丁必须移除全部内容")
		}
	} else if !dryRun {
		c.staged, err = stageRootFile(root, c.target, updated, c.original)
	}
	return err
}

func (r *toolRuntime) applyGitPatch(ctx context.Context, diff string) (string, error) {
	changes, err := gitChanges(diff)
	if err != nil {
		return "", err
	}
	root, _, err := rootedPath(r.fileRoots, ".")
	if err != nil {
		return "", err
	}
	defer root.Close()
	defer func() {
		for _, c := range changes {
			if c.staged != "" {
				root.Remove(c.staged)
			}
		}
	}()
	prepare := func(dryRun bool) error {
		for i := range changes {
			if err := ctx.Err(); err != nil {
				return err
			}
			c := &changes[i]
			if err := c.prepare(root, dryRun); err != nil {
				return c.fileError(err)
			}
		}
		return nil
	}
	if err := prepare(true); err != nil {
		return "", err
	}
	if r.approve != nil {
		if err := r.approve(ctx, "fs://patch\ndiff="+diff); err != nil {
			return "", err
		}
	}
	if err := prepare(false); err != nil {
		return "", err
	}
	if err := commitGitChanges(ctx, root, changes); err != nil {
		return "", err
	}
	results := make([]string, len(changes))
	for i := range changes {
		results[i] = changes[i].result()
	}
	return strings.Join(results, "\n"), nil
}

// Keep originals alongside their targets until every rename has succeeded.
// Undo completed renames in reverse order if any later operation fails.
func commitGitChanges(ctx context.Context, root *os.Root, changes []gitChange) (err error) {
	rootFileCommit.Lock()
	defer rootFileCommit.Unlock()
	type move struct{ from, to string }
	var moves []move
	var backups []string
	rename := func(from, to string) error {
		if err := root.Rename(from, to); err != nil {
			return err
		}
		moves = append(moves, move{from, to})
		return nil
	}
	defer func() {
		if err != nil {
			for i := len(moves) - 1; i >= 0; i-- {
				err = errors.Join(err, root.Rename(moves[i].to, moves[i].from))
			}
			return
		}
		for _, path := range backups {
			root.Remove(path)
		}
	}()
	for i := range changes {
		if err := ctx.Err(); err != nil {
			return err
		}
		c := &changes[i]
		if err := c.check(root); err != nil {
			return c.fileError(err)
		}
		// A final in-place edit needs no backup. A successful atomic
		// replacement completes the patch, and a failed one leaves it intact.
		if c.source == c.target && i == len(changes)-1 {
			return root.Rename(c.staged, c.target)
		}
		if c.pureRename() {
			if err := rename(c.source, c.target); err != nil {
				return err
			}
			continue
		}
		if c.source != "" {
			backup := filepath.Join(filepath.Dir(c.source), ".onecha-"+rand.Text())
			if err := rename(c.source, backup); err != nil {
				return err
			}
			backups = append(backups, backup)
		}
		if c.target != "" {
			if err := rename(c.staged, c.target); err != nil {
				return err
			}
		}
	}
	return nil
}
