// Package fsout contains the fsOut node implementation.
package fsout

import (
	"context"
	_ "embed"
	"fmt"
	"github.com/dracory/nodebase"
	nodestore "github.com/dracory/nodestore"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
)

//go:embed editor.html
var editorHTML string

func factory(n nodestore.NodeInterface, e nodebase.NodeHost) (nodebase.NodeExecutor, error) {
	c := new(FsOutConfig)
	if err := nodebase.DecodeConfig(n, c); err != nil {
		return nil, err
	}
	return NewFsOutNode(n, c, e), nil
}

// init registers the fsOut node with the core set.
func init() {
	nodebase.MustRegisterNode(nodebase.NodeRegistration{
		Descriptor: nodebase.NodeDescriptor{
			Type:        "fsOut",
			Name:        "FS Out",
			Description: "Writes the payload to a local/sftp/ftp directory locator (Switch-style send)",
			Icon:        "save",
			Category:    "Storage",
			Set:         "core",
			Schema:      schema,
			EditorHTML:  editorHTML,
		},
		Factory: factory,
	})
}

// schema is the JSON schema the editor serves for the fsOut node.
var schema = map[string]interface{}{
	"type": "object",
	"properties": map[string]interface{}{
		"location": map[string]interface{}{
			"type":        "string",
			"title":       "Location",
			"description": "Target directory locator: a local path, sftp://user@host/path or ftp://user@host/path. The file is written to location/filename",
		},
		"filename": map[string]interface{}{
			"type":        "string",
			"title":       "Filename",
			"description": "Base name to write; with filenameType \"msg\" the message's filename property is used, with \"flow\"/\"global\" the value is read from that context scope (message/context names are reduced to their base name)",
		},
		"filenameType": map[string]interface{}{
			"type":    "string",
			"title":   "Filename Source",
			"enum":    []string{"fixed", "msg", "flow", "global"},
			"default": "fixed",
		},
		"appendNewline": map[string]interface{}{
			"type":        "boolean",
			"title":       "Append Newline",
			"description": "Append \\n to every written payload",
			"default":     false,
		},
		"overwriteFile": map[string]interface{}{
			"type":    "string",
			"title":   "If File Exists",
			"enum":    []string{"true", "false", "delete"},
			"default": "true",
			"description": "true: overwrite via tmp+rename (atomic on local/sftp); " +
				"false: append; delete: remove first then write fresh",
		},
		"createDir": map[string]interface{}{
			"type":        "boolean",
			"title":       "Create Directory",
			"description": "Create missing locator directories (mkdir -p)",
			"default":     false,
		},
		"encoding": map[string]interface{}{
			"type":        "string",
			"title":       "Encoding",
			"enum":        []string{"utf8", "base64", "hex"},
			"default":     "utf8",
			"description": "base64/hex decode a string payload before writing",
		},
		"password": map[string]interface{}{
			"type":        "string",
			"title":       "Password",
			"format":      "credential",
			"description": "Remote locator password, or the keyFile passphrase (credential: masked, never exported)",
		},
		"keyFile": map[string]interface{}{
			"type":        "string",
			"title":       "SSH Key File",
			"description": "sftp locators: local path to an SSH private key",
		},
		"hostKey": map[string]interface{}{
			"type":        "string",
			"title":       "Host Key",
			"description": "sftp locators: expected host public key (authorized_keys or base64); required unless acceptAnyHostKey is set",
		},
		"acceptAnyHostKey": map[string]interface{}{
			"type":        "boolean",
			"title":       "Accept Any Host Key",
			"description": "sftp locators: skip host-key verification (INSECURE — vulnerable to MITM; prefer pinning hostKey)",
			"default":     false,
		},
	},
	"required": []string{"location"},
}

// FsOutConfig holds the fsOut node configuration — the remote-capable
// sibling of FileConfig.
type FsOutConfig struct {
	// Location is the target DIRECTORY locator: a local path or
	// sftp:// / ftp:// URI. The written file lives at
	// location/filename.
	Location string `json:"location"`
	// Filename is the base name to write (fixed mode); with
	// FilenameType "msg" the message's filename property is used —
	// a full msg filename is reduced to its base name so a remote
	// path cannot escape the locator dir.
	Filename     string `json:"filename"`
	FilenameType string `json:"filenameType"`
	// AppendNewline appends \n to every written payload.
	AppendNewline bool `json:"appendNewline"`
	// OverwriteFile: "true" (default) truncates, "false" appends,
	// "delete" removes the file first then writes fresh.
	OverwriteFile string `json:"overwriteFile"`
	// CreateDir creates missing locator directories (mkdir -p).
	CreateDir bool `json:"createDir"`
	// Encoding decodes a string payload before writing (same values
	// as the file node).
	Encoding string `json:"encoding"`
	// Credentials for remote locators; Password is credential-typed.
	Password         string `json:"password"`
	KeyFile          string `json:"keyFile"`
	HostKey          string `json:"hostKey"`
	AcceptAnyHostKey bool   `json:"acceptAnyHostKey"`
}

// FsOutNode writes the payload to a file under a dir locator, then
// passes the message through with the resolved path in Metadata.
// The Fs is opened per message and closed after the write — remote
// delivery is a per-item dial (Switch's send model); volume flows
// should prefer the file node on a mount.
type FsOutNode struct {
	*nodebase.BaseNode
	config *FsOutConfig
	host   nodebase.NodeHost
}

// Execute resolves the target, writes via tmp+rename, and stamps the
// resolved locator path into Metadata["filename"].
func (n *FsOutNode) Execute(ctx context.Context, input nodestore.MessageInterface) (nodestore.MessageInterface, error) {
	mode := nodebase.ResolveFileAccessMode(n.host)
	if mode == nodebase.FileAccessDisabled {
		if scheme, _, _, err := nodebase.ParseFsLocator(n.config.Location); err == nil && scheme != "file" {
			return nil, fmt.Errorf("fsOut: %w", nodebase.ErrFilesystemAccessDisabled)
		}
	}
	name, err := nodebase.FileFilenameValue(n.config.Filename, n.config.FilenameType, input, n.host, n.GetWorkflowID())
	if err != nil {
		return nil, fmt.Errorf("fsOut: %w", err)
	}
	name = baseName(name)
	if name == "" {
		return nil, fmt.Errorf("fsOut: filename is empty")
	}

	fsys, dir, err := nodebase.OpenFs(n.config.Location, &nodebase.FsCredentials{
		Password:         n.config.Password,
		KeyFile:          n.config.KeyFile,
		HostKey:          n.config.HostKey,
		AcceptAnyHostKey: n.config.AcceptAnyHostKey,
	})
	if err != nil {
		return nil, fmt.Errorf("fsOut: %w", err)
	}
	defer func() { _ = fsys.Close() }()
	// Local locators honour the host filesystem access policy like
	// file/fileIn. Remote locators cannot be confined to a local root, but
	// the default disabled posture still denies them explicitly.
	_, isLocal := fsys.(nodebase.LocalFs)
	root := ""
	if n.host != nil {
		root = n.host.FileRootPath()
	}
	if isLocal {
		resolved, err := nodebase.ResolveFilePathWithMode(mode, root, dir)
		if err != nil {
			return nil, fmt.Errorf("fsOut: %w", err)
		}
		dir = resolved
	} else if mode == nodebase.FileAccessDisabled {
		return nil, fmt.Errorf("fsOut: %w", nodebase.ErrFilesystemAccessDisabled)
	}

	if n.config.CreateDir {
		if err := fsys.MkdirAll(dir); err != nil {
			return nil, fmt.Errorf("fsOut mkdir failed: %w", err)
		}
	}

	content, err := nodebase.EncodeFilePayload(input.GetPayload(), n.config.Encoding)
	if err != nil {
		return nil, err
	}
	if n.config.AppendNewline {
		content = append(content, '\n')
	}

	final := fsys.Join(dir, name)
	if isLocal && mode == nodebase.FileAccessConfined {
		resolved, err := nodebase.ResolveFilePathWithMode(mode, root, final)
		if err != nil {
			return nil, fmt.Errorf("fsOut: %w", err)
		}
		if n.config.OverwriteFile == "false" {
			// Append follows an in-root symlink to its validated target.
			// Overwrite/delete operate on the requested entry instead:
			// rename/unlink must replace the symlink itself rather than
			// destroy the target's contents.
			final = resolved
		}
	}
	if n.config.OverwriteFile == "false" {
		if err := fsys.AppendFile(final, content); err != nil {
			return nil, fmt.Errorf("fsOut append failed: %w", err)
		}
	} else {
		if n.config.OverwriteFile == "delete" && !(isLocal && mode == nodebase.FileAccessConfined) {
			if err := fsys.Remove(final); err != nil {
				return nil, fmt.Errorf("fsOut delete failed: %w", err)
			}
		}
		if isLocal && mode == nodebase.FileAccessConfined {
			// The temporary file is opened O_EXCL, so a pre-existing
			// symlink cannot redirect the write outside the root.
			if err := writeLocalAtomic(final, content, n.config.OverwriteFile == "delete"); err != nil {
				return nil, fmt.Errorf("fsOut write failed: %w", err)
			}
		} else {
			// Atomic-ish publish: write a tmp sibling then rename so a
			// consumer never sees a truncated file. FTP rename is not
			// atomic (documented) but never yields a partial final file.
			tmp := final + ".tmp"
			if err := fsys.WriteFile(tmp, content); err != nil {
				return nil, fmt.Errorf("fsOut write failed: %w", err)
			}
			if err := fsys.Rename(tmp, final); err != nil {
				_ = fsys.Remove(tmp)
				return nil, fmt.Errorf("fsOut commit failed: %w", err)
			}
		}
	}

	metadata := nodebase.CloneMetadata(input)
	metadata["filename"] = final
	return nodestore.NewMessage().SetPayload(input.GetPayload()).SetMetadata(metadata).SetTimestamp(input.GetTimestamp()), nil
}

var localTempCounter atomic.Uint64

// writeLocalAtomic stages the complete replacement before any requested
// delete. The temporary component is short and opened O_EXCL with mode
// 0644, so restrictive process umasks still apply and long output names
// do not overflow the filesystem component limit.
func writeLocalAtomic(final string, content []byte, deleteFirst bool) error {
	dir := filepath.Dir(final)
	var tmp string
	var tmpFile *os.File
	for range 100 {
		tmp = filepath.Join(dir, "."+localTempName())
		f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if err != nil {
			if os.IsExist(err) {
				continue
			}
			return err
		}
		tmpFile = f
		break
	}
	if tmpFile == nil {
		return fmt.Errorf("cannot allocate temporary output file")
	}
	defer func() { _ = os.Remove(tmp) }()
	if _, err := tmpFile.Write(content); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	if deleteFirst {
		if err := os.Remove(final); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return os.Rename(tmp, final)
}

func localTempName() string {
	return fmt.Sprintf("tmp-%x-%x", os.Getpid(), localTempCounter.Add(1))
}

// baseName reduces a message-supplied filename to its last path
// segment so msg filenames cannot escape the locator directory.
func baseName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	name = strings.ReplaceAll(name, "\\", "/")
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	return name
}

// Validate checks the fsOut configuration.
func (n *FsOutNode) Validate() error {
	if err := n.BaseNode.Validate(); err != nil {
		return err
	}
	if strings.TrimSpace(n.config.Location) == "" {
		return fmt.Errorf("fsOut requires a location")
	}
	// See fsIn: a userinfo password in the locator URI would leak
	// into the exported flow document.
	if u, err := url.Parse(n.config.Location); err == nil && u.User != nil {
		if _, hasPw := u.User.Password(); hasPw {
			return fmt.Errorf("fsOut: password in the locator URI is not allowed — use the credential \"password\" field")
		}
	}
	switch n.config.OverwriteFile {
	case "", "true", "false", "delete":
	default:
		return fmt.Errorf("invalid overwriteFile %q", n.config.OverwriteFile)
	}
	switch n.config.Encoding {
	case "", "utf8", "none", "base64", "hex":
	default:
		return fmt.Errorf("invalid encoding %q", n.config.Encoding)
	}
	return nil
}

// NewFsOutNode creates a new fsOut node.
func NewFsOutNode(node nodestore.NodeInterface, config *FsOutConfig, host nodebase.NodeHost) *FsOutNode {
	return &FsOutNode{
		BaseNode: nodebase.NewBaseNode(node),
		config:   config,
		host:     host,
	}
}

// Execute resolves the target, writes via tmp+rename, and stamps the
// resolved locator path into Metadata["filename"].
