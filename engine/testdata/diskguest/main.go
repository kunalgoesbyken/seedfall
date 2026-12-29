package main

import (
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"slices"
	"strings"
	"syscall"
)

const (
	bigDir   = 1500
	pageSize = 4096
)

func must(err error, what string) {
	if err != nil {
		log.Fatalf("%s: %v", what, err)
	}
}

func wantErr(err, want error, what string) {
	if !errors.Is(err, want) {
		log.Fatalf("%s: got %v, want %v", what, err, want)
	}
}

func fill(dir string, n int) {
	must(os.Mkdir(dir, 0o755), "mkdir "+dir)
	for i := range n {
		must(os.WriteFile(fmt.Sprintf("%s/f%04d", dir, i), nil, 0o644), "create")
	}
}

func readdir() {
	fill("removeall", bigDir)
	must(os.RemoveAll("removeall"), "RemoveAll")
	if _, err := os.Stat("removeall"); !errors.Is(err, os.ErrNotExist) {
		log.Fatalf("directory survived RemoveAll: %v", err)
	}

	fill("drain", bigDir)
	d, err := os.Open("drain")
	must(err, "open drain")
	seen := map[string]int{}
	for {
		names, err := d.Readdirnames(100)
		for _, name := range names {
			seen[name]++
			must(os.Remove("drain/"+name), "remove")
		}
		if err != nil || len(names) == 0 {
			break
		}
	}
	d.Close()
	left, err := os.ReadDir("drain")
	must(err, "readdir drain")
	if len(seen) != bigDir || len(left) != 0 {
		log.Fatalf("drain: listed %d of %d names, %d left", len(seen), bigDir, len(left))
	}
	for name, n := range seen {
		if n != 1 {
			log.Fatalf("drain: %s listed %d times", name, n)
		}
	}

	fill("grow", 1000)
	d, err = os.Open("grow")
	must(err, "open grow")
	var order []string
	for i := 0; ; i++ {
		names, err := d.Readdirnames(100)
		order = append(order, names...)
		if i == 4 {
			must(os.WriteFile("grow/zz-new", nil, 0o644), "create while listing")
			must(os.Remove("grow/f0000"), "remove a listed name")
			must(os.Remove("grow/f0999"), "remove a name not listed yet")
		}
		if err != nil || len(names) == 0 {
			break
		}
	}
	d.Close()
	var want []string
	for i := range 999 {
		want = append(want, fmt.Sprintf("f%04d", i))
	}
	if got := slices.DeleteFunc(slices.Clone(order), func(n string) bool { return n == "zz-new" || n == "f0999" }); !slices.Equal(got, want) {
		log.Fatalf("listing while the directory changed has %d names, want the %d that stayed, each once", len(got), len(want))
	}
	if !slices.IsSorted(order) {
		log.Fatal("listing is not in name order")
	}

	fill("still", 50)
	d, err = os.Open("still")
	must(err, "open still")
	var paged []string
	for {
		names, err := d.Readdirnames(7)
		paged = append(paged, names...)
		if err != nil || len(names) == 0 {
			break
		}
	}
	must(d.Close(), "close")
	all, err := os.ReadDir("still")
	must(err, "readdir still")
	if len(paged) != len(all) {
		log.Fatalf("paged listing has %d names, ReadDir %d", len(paged), len(all))
	}
	for i, e := range all {
		if paged[i] != e.Name() {
			log.Fatalf("paged listing differs at %d: %s, %s", i, paged[i], e.Name())
		}
	}
}

func tree(root string, entries ...string) {
	must(os.MkdirAll(root, 0o755), "mkdir "+root)
	for _, e := range entries {
		p := root + "/" + strings.TrimSuffix(e, "/")
		if strings.HasSuffix(e, "/") {
			must(os.MkdirAll(p, 0o755), "mkdir "+p)
			continue
		}
		must(os.WriteFile(p, []byte(e), 0o644), "create "+p)
	}
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func renames() {
	rows := []struct {
		name     string
		setup    []string
		from, to string
		want     error
		have     []string
		gone     []string
	}{
		{"same directory", []string{"d/", "d/f"}, "d", "d", nil, []string{"d", "d/f"}, nil},
		{"into itself", []string{"a/"}, "a", "a/b", syscall.EINVAL, []string{"a"}, []string{"a/b"}},
		{"deep inside itself", []string{"a/", "a/x/"}, "a", "a/x/y", syscall.EINVAL, []string{"a/x"}, nil},
		{"name sharing a prefix", []string{"a/", "a/f", "ab/"}, "a", "ab", nil, []string{"ab/f"}, []string{"a"}},
		{"onto a non-empty directory", []string{"a/", "b/", "b/x"}, "a", "b", syscall.ENOTEMPTY, []string{"a", "b/x"}, nil},
		{"onto an empty directory", []string{"a/", "a/f", "b/"}, "a", "b", nil, []string{"b/f"}, []string{"a"}},
		{"file onto a directory", []string{"f", "b/"}, "f", "b", syscall.EISDIR, []string{"f", "b"}, nil},
		{"directory onto a file", []string{"a/", "f"}, "a", "f", syscall.ENOTDIR, []string{"a", "f"}, nil},
		{"onto its parent", []string{"a/", "a/b/"}, "a/b", "a", syscall.ENOTEMPTY, []string{"a/b"}, nil},
		{"a tree moves whole", []string{"a/", "a/x/", "a/x/y", "a/z"}, "a", "m", nil, []string{"m/x/y", "m/z"}, []string{"a"}},
		{"a file replaces a file", []string{"f", "g"}, "f", "g", nil, []string{"g"}, []string{"f"}},
	}
	for i, r := range rows {
		root := fmt.Sprintf("row%02d", i)
		tree(root, r.setup...)
		err := syscall.Rename(root+"/"+r.from, root+"/"+r.to)
		if r.want == nil {
			must(err, r.name)
		} else {
			wantErr(err, r.want, r.name)
		}
		for _, p := range r.have {
			if !exists(root + "/" + p) {
				log.Fatalf("%s: %s is missing", r.name, p)
			}
		}
		for _, p := range r.gone {
			if exists(root + "/" + p) {
				log.Fatalf("%s: %s is still there", r.name, p)
			}
		}
	}
	tree("viaLink", "d/", "d/f")
	must(os.Symlink(".", "viaLink/l"), "symlink")
	must(syscall.Rename("viaLink/d", "viaLink/l/d"), "rename through a link to itself")
	if !exists("viaLink/d/f") {
		log.Fatal("renaming a directory onto itself through a link lost its files")
	}
	wantErr(syscall.Rename(".", "elsewhere"), syscall.EINVAL, "rename the root")
}

func sizes() {
	f, err := os.OpenFile("s", os.O_CREATE|os.O_RDWR, 0o644)
	must(err, "create")
	fd := int(f.Fd())
	wantErr(f.Truncate(-1), syscall.EINVAL, "negative truncate")
	_, err = syscall.Pwrite(fd, []byte("x"), -5)
	wantErr(err, syscall.EINVAL, "negative pwrite offset")
	_, err = syscall.Pread(fd, make([]byte, 1), -1)
	wantErr(err, syscall.EINVAL, "negative pread offset")
	wantErr(f.Truncate(1<<62), syscall.EFBIG, "huge truncate")
	_, err = syscall.Pwrite(fd, []byte("xy"), math.MaxInt64)
	wantErr(err, syscall.EFBIG, "pwrite whose end overflows")
	_, err = f.Seek(1<<62, 0)
	must(err, "seek far")
	_, err = f.Write([]byte("x"))
	wantErr(err, syscall.EFBIG, "write after a far seek")
	_, err = f.Seek(0, 0)
	must(err, "seek back")
	_, err = f.Write([]byte("ok"))
	must(err, "write after the refusals")
	got := make([]byte, 2)
	_, err = f.ReadAt(got, 0)
	must(err, "read back")
	if string(got) != "ok" {
		log.Fatalf("file holds %q", got)
	}
	must(f.Truncate(pageSize), "ordinary truncate")
}

func mappings() {
	f, err := os.OpenFile("unlinked", os.O_CREATE|os.O_RDWR, 0o644)
	must(err, "create")
	fd := int(f.Fd())
	must(f.Truncate(2*pageSize), "size")
	must(os.Remove("unlinked"), "unlink")
	b, err := syscall.Mmap(fd, 0, pageSize, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	must(err, "mmap an unlinked file")
	b[0] = 'm'
	must(syscall.Msync(b, syscall.MS_SYNC), "msync an unlinked file")
	got := make([]byte, 1)
	_, err = f.ReadAt(got, 0)
	must(err, "read")
	if got[0] != 'm' {
		log.Fatalf("read %q, want the mapped write", got)
	}
	must(syscall.Munmap(b), "munmap an unlinked file")

	must(os.WriteFile("replaced", make([]byte, 2*pageSize), 0o644), "create")
	r, err := os.OpenFile("replaced", os.O_RDWR, 0)
	must(err, "open")
	must(os.WriteFile("other", []byte("other"), 0o644), "create other")
	must(syscall.Rename("other", "replaced"), "replace")
	b, err = syscall.Mmap(int(r.Fd()), 0, pageSize, syscall.PROT_READ, syscall.MAP_SHARED)
	must(err, "mmap a replaced file")
	must(syscall.Munmap(b), "munmap")

	for _, off := range []int64{-1, 100, pageSize + 1} {
		_, err := syscall.Mmap(fd, off, pageSize, syscall.PROT_READ, syscall.MAP_SHARED)
		wantErr(err, syscall.EINVAL, fmt.Sprintf("mmap offset %d", off))
	}
	b, err = syscall.Mmap(fd, pageSize, pageSize, syscall.PROT_READ, syscall.MAP_SHARED)
	must(err, "mmap an aligned offset")
	must(syscall.Munmap(b), "munmap")
	must(f.Close(), "close")
	_, err = syscall.Mmap(fd, 0, pageSize, syscall.PROT_READ, syscall.MAP_SHARED)
	wantErr(err, syscall.EBADF, "mmap a closed descriptor")
}

func main() {
	switch os.Args[1] {
	case "readdir":
		readdir()
	case "rename":
		renames()
	case "size":
		sizes()
	case "mmap":
		mappings()
	default:
		log.Fatalf("unknown case %q", os.Args[1])
	}
}
