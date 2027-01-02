// Command releasepack builds portable archives without workstation metadata.
package main

import (
	"archive/tar"
	"compress/gzip"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

func main() {
	root := flag.String("root", "", "staging directory or source tree")
	out := flag.String("out", "", "destination .tar.gz")
	manifest := flag.String("manifest", "", "source files, one path per line; omit only for staged binaries")
	flag.Parse()
	if *root == "" || !strings.HasSuffix(*out, ".tar.gz") || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := pack(*root, *out, *manifest); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

var sensitive = regexp.MustCompile(`(?i)(^|/)(\.git|\.env|\.env\.trade|secrets|wallets|\.cache|\.DS_Store|.*\.private\.md|.*\.(wallet|vault|teon-vault)\.json|priv_validator_.*\.json|node_key\.json|.*\.(key|pem|pfx|p12))$`)
var privateData = regexp.MustCompile(`(?i)-----BEGIN ([A-Z0-9 ]+ )?PRIVATE KEY-----|"(private_key|priv_key|mldsa65_seed)"\s*:\s*("[a-z0-9+/=]{32,}"|\{)|(/Users/|/home/)[a-z0-9._-]+/|[A-Z]:\\Users\\`)

func pack(root, dest, manifest string) error {
	var paths []string
	if manifest != "" {
		data, err := os.ReadFile(manifest)
		if err != nil {
			return err
		}
		paths = strings.Split(strings.TrimSpace(string(data)), "\n")
		slices.Sort(paths)
	} else if err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == root {
			return err
		}
		rel, err := filepath.Rel(root, path)
		paths = append(paths, filepath.ToSlash(rel))
		return err
	}); err != nil {
		return err
	}
	tree, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer tree.Close()
	f, err := os.CreateTemp(filepath.Dir(dest), ".release-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	prefix := strings.TrimSuffix(filepath.Base(dest), ".tar.gz")
	if !fs.ValidPath(prefix) || prefix == "." || prefix == ".." {
		return fmt.Errorf("invalid archive name")
	}
	for i, path := range paths {
		if !fs.ValidPath(path) || path == "." || strings.ContainsAny(path, "\\\r") ||
			(i > 0 && paths[i-1] == path) {
			return fmt.Errorf("invalid or duplicate path %q", path)
		}
		for part := range strings.SplitSeq(path, "/") {
			if sensitive.MatchString(part) || (manifest != "" && (part == "data" || part == "bin" || part == "dist")) {
				return fmt.Errorf("forbidden release path %q", path)
			}
		}
		info, err := tree.Lstat(path)
		if err != nil {
			return err
		}
		h := tar.Header{Name: prefix + "/" + path, Mode: 0644, Typeflag: tar.TypeReg, Format: tar.FormatUSTAR}
		if info.IsDir() && manifest == "" {
			h.Typeflag, h.Mode = tar.TypeDir, 0755
			if err := tw.WriteHeader(&h); err != nil {
				return err
			}
			continue
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("not a regular file: %q", path)
		}
		if strings.HasSuffix(path, ".sh") || strings.HasPrefix(path, "bin/") {
			h.Mode = 0755
		}
		h.Size = info.Size()
		if err := tw.WriteHeader(&h); err != nil {
			return err
		}
		if err := writeFile(tree, path, tw); err != nil {
			return err
		}
	}
	for _, closer := range []io.Closer{tw, gz, f} {
		if err := closer.Close(); err != nil {
			return err
		}
	}
	if err := os.Chmod(f.Name(), 0644); err != nil {
		return err
	}
	return os.Rename(f.Name(), dest)
}

func writeFile(tree *os.Root, path string, w io.Writer) error {
	f, err := tree.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if strings.HasPrefix(path, "bin/") {
		_, err = io.Copy(w, f)
		return err
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return err
	}
	if privateData.Match(data) {
		return fmt.Errorf("possible private data in %q", path)
	}
	_, err = w.Write(data)
	return err
}
