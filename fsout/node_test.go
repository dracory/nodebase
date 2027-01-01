package fsout

// Pack-local unit tests for the fsOut node — local-locator writes via
// tmp+rename, append/delete modes, baseName sandboxing and validation.

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dracory/nodebase"
	"github.com/dracory/nodebase/internal/testhost"
	nodestore "github.com/dracory/nodestore"
)

func newNode(cfg *FsOutConfig) *FsOutNode {
	host := testhost.New(nodebase.FileAccessUnrestricted, "")
	return NewFsOutNode(nodestore.NewNode("f1", "fsOut"), cfg, host)
}

func TestFsOutWrite(t *testing.T) {
	dir := t.TempDir()
	n := newNode(&FsOutConfig{Location: dir, Filename: "out.txt"})
	msg := nodestore.NewMessage().SetPayload("hello")
	out, err := n.Execute(context.Background(), msg)
	if err != nil {
		t.Fatalf("execute failed: %v", err)
	}
	want := filepath.Join(dir, "out.txt")
	if out.GetMetadata()["filename"] != want {
		t.Fatalf("filename metadata wrong: %v", out.GetMetadata()["filename"])
	}
	b, _ := os.ReadFile(want)
	if string(b) != "hello" {
		t.Fatalf("content wrong: %q", b)
	}
	// no .tmp left behind
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("tmp file leaked: %v", entries)
	}
}

func TestFsOutAppend(t *testing.T) {
	dir := t.TempDir()
	n := newNode(&FsOutConfig{Location: dir, Filename: "a.txt", OverwriteFile: "false", AppendNewline: true})
	_, _ = n.Execute(context.Background(), nodestore.NewMessage().SetPayload("x"))
	_, _ = n.Execute(context.Background(), nodestore.NewMessage().SetPayload("y"))
	b, _ := os.ReadFile(filepath.Join(dir, "a.txt"))
	if string(b) != "x\ny\n" {
		t.Fatalf("append wrong: %q", b)
	}
}

func TestFsOutDeleteAndCreateDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested")
	_ = os.MkdirAll(dir, 0755)
	_ = os.WriteFile(filepath.Join(dir, "d.txt"), []byte("old"), 0644)
	n := newNode(&FsOutConfig{Location: dir, Filename: "d.txt", OverwriteFile: "delete"})
	if _, err := n.Execute(context.Background(), nodestore.NewMessage().SetPayload("new")); err != nil {
		t.Fatalf("execute failed: %v", err)
	}
	// createDir on missing locator
	dir2 := filepath.Join(t.TempDir(), "x", "y")
	n2 := newNode(&FsOutConfig{Location: dir2, Filename: "f.txt", CreateDir: true})
	if _, err := n2.Execute(context.Background(), nodestore.NewMessage().SetPayload("z")); err != nil {
		t.Fatalf("createDir execute failed: %v", err)
	}
}

func TestFsOutMsgFilename(t *testing.T) {
	dir := t.TempDir()
	n := newNode(&FsOutConfig{Location: dir, FilenameType: "msg"})
	msg := nodestore.NewMessage().SetPayload(map[string]interface{}{"filename": "/evil/../sub/out.txt"})
	out, err := n.Execute(context.Background(), msg)
	if err != nil {
		t.Fatalf("execute failed: %v", err)
	}
	// reduced to base name — cannot escape the locator dir
	if out.GetMetadata()["filename"] != filepath.Join(dir, "out.txt") {
		t.Fatalf("msg filename should be base-named: %v", out.GetMetadata()["filename"])
	}
	// missing filename errors
	if _, err := n.Execute(context.Background(), nodestore.NewMessage()); err == nil {
		t.Fatal("missing filename should error")
	}
}

func TestFsOutBadLocator(t *testing.T) {
	n := newNode(&FsOutConfig{Location: "s3://bucket/x", Filename: "f"})
	if _, err := n.Execute(context.Background(), nodestore.NewMessage().SetPayload("x")); err == nil {
		t.Fatal("unsupported scheme should error")
	}
	n2 := newNode(&FsOutConfig{Location: t.TempDir()})
	if _, err := n2.Execute(context.Background(), nodestore.NewMessage().SetPayload("x")); err == nil {
		t.Fatal("empty filename should error")
	}
}

func TestFsOutDisabledRejectsLocalAndRemote(t *testing.T) {
	host := testhost.New(nodebase.FileAccessDisabled, "")
	for _, location := range []string{t.TempDir(), "sftp://user@example.invalid/incoming"} {
		n := NewFsOutNode(nodestore.NewNode("f1", "fsOut"), &FsOutConfig{Location: location, Filename: "out.txt"}, host)
		_, err := n.Execute(context.Background(), nodestore.NewMessage().SetPayload("x"))
		if err == nil || !strings.Contains(err.Error(), "filesystem access disabled") {
			t.Fatalf("location %q should fail closed: %v", location, err)
		}
	}
}

func TestFsOutConfinedRejectsSymlinkEscape(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires platform privileges")
	}
	root := t.TempDir()
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "escape.txt")
	if err := os.WriteFile(outsideFile, []byte("original"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(root, "out.txt")); err != nil {
		t.Fatal(err)
	}
	for _, overwrite := range []string{"false", "true"} {
		host := testhost.New(nodebase.FileAccessConfined, root)
		n := NewFsOutNode(nodestore.NewNode("f1", "fsOut"), &FsOutConfig{Location: root, Filename: "out.txt", OverwriteFile: overwrite}, host)
		_, err := n.Execute(context.Background(), nodestore.NewMessage().SetPayload("evil"))
		if err == nil || !strings.Contains(err.Error(), "escapes file root") {
			t.Fatalf("overwrite %q should reject the symlink escape: %v", overwrite, err)
		}
	}
	b, err := os.ReadFile(outsideFile)
	if err != nil || string(b) != "original" {
		t.Fatalf("outside file changed: %q, %v", b, err)
	}
}

func TestFsOutConfinedOverwriteReplacesSymlinkNotTarget(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires platform privileges")
	}
	root := t.TempDir()
	target := filepath.Join(root, "archive.txt")
	if err := os.WriteFile(target, []byte("original"), 0644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "latest.txt")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	host := testhost.New(nodebase.FileAccessConfined, root)
	n := NewFsOutNode(nodestore.NewNode("f1", "fsOut"), &FsOutConfig{Location: root, Filename: "latest.txt"}, host)
	if _, err := n.Execute(context.Background(), nodestore.NewMessage().SetPayload("new")); err != nil {
		t.Fatalf("execute failed: %v", err)
	}
	if b, _ := os.ReadFile(target); string(b) != "original" {
		t.Fatalf("overwrite should preserve the symlink target: %q", b)
	}
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		t.Fatal("overwrite should replace the symlink entry itself")
	}
	if b, _ := os.ReadFile(link); string(b) != "new" {
		t.Fatalf("replacement content wrong: %q", b)
	}
}

func TestFsOutConfinedDeleteFirstLongName(t *testing.T) {
	root := t.TempDir()
	name := strings.Repeat("a", 240) + ".txt"
	final := filepath.Join(root, name)
	if err := os.WriteFile(final, []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	host := testhost.New(nodebase.FileAccessConfined, root)
	n := NewFsOutNode(nodestore.NewNode("f1", "fsOut"), &FsOutConfig{Location: root, Filename: name, OverwriteFile: "delete"}, host)
	if _, err := n.Execute(context.Background(), nodestore.NewMessage().SetPayload("new")); err != nil {
		t.Fatalf("delete-first long name failed: %v", err)
	}
	if b, _ := os.ReadFile(final); string(b) != "new" {
		t.Fatalf("replacement content wrong: %q", b)
	}
}

func TestFsOutValidate(t *testing.T) {
	if err := newNode(&FsOutConfig{Location: "/tmp"}).Validate(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	if err := newNode(&FsOutConfig{Location: "  "}).Validate(); err == nil {
		t.Fatal("empty location should fail")
	}
	if err := newNode(&FsOutConfig{Location: "sftp://u:pw@h/x"}).Validate(); err == nil {
		t.Fatal("password in URI should fail validation")
	}
	if err := newNode(&FsOutConfig{Location: "/tmp", OverwriteFile: "bogus"}).Validate(); err == nil {
		t.Fatal("bad overwriteFile should fail")
	}
	if err := newNode(&FsOutConfig{Location: "/tmp", Encoding: "bogus"}).Validate(); err == nil {
		t.Fatal("bad encoding should fail")
	}
}
