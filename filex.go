package nodebase

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	nodestore "github.com/dracory/nodestore"
	"path/filepath"
	"strings"
)

// File-path/payload helpers shared by the filesystem nodes (file,
// fileIn, fsIn, fsOut, watch, tail).

// FileAccessMode is the host's filesystem access policy for local file
// nodes. The zero value is disabled so an unconfigured host fails closed.
type FileAccessMode int

const (
	// FileAccessDisabled denies every local filesystem node path.
	FileAccessDisabled FileAccessMode = iota
	// FileAccessConfined restricts local filesystem node paths to FileRoot.
	FileAccessConfined
	// FileAccessUnrestricted deliberately preserves Node-RED's unrestricted
	// filesystem behavior. It must be opted into by the host application.
	FileAccessUnrestricted
)

func (m FileAccessMode) String() string {
	switch m {
	case FileAccessConfined:
		return "confined"
	case FileAccessUnrestricted:
		return "unrestricted"
	default:
		return "disabled"
	}
}

type fileAccessModeHost interface {
	FileAccessMode() FileAccessMode
}

// ResolveFileAccessMode resolves the effective host policy. Hosts that do
// not implement the optional FileAccessMode method fail closed when no root
// is configured; a non-empty FileRootPath preserves their existing confined
// behavior. A nil host is also an unconfigured host and fails closed.
func ResolveFileAccessMode(host NodeHost) FileAccessMode {
	if host == nil {
		return FileAccessDisabled
	}
	if h, ok := host.(fileAccessModeHost); ok {
		switch h.FileAccessMode() {
		case FileAccessConfined:
			return FileAccessConfined
		case FileAccessUnrestricted:
			return FileAccessUnrestricted
		default:
			return FileAccessDisabled
		}
	}
	if host.FileRootPath() != "" {
		return FileAccessConfined
	}
	return FileAccessDisabled
}

// ErrFilesystemAccessDisabled is returned when a filesystem node runs under
// the default disabled access policy.
var ErrFilesystemAccessDisabled = errors.New("filesystem access disabled: configure a file root or explicitly enable unrestricted filesystem access")

// resolveDeepestSymlinkedPath resolves path through its deepest
// existing ancestor when path itself does not exist yet. Missing path
// suffixes are reattached lexically after the ancestor resolution.
func resolveDeepestSymlinkedPath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	missing := []string{}
	cur := path
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return path
		}
		missing = append(missing, filepath.Base(cur))
		cur = parent
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			for i := len(missing) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, missing[i])
			}
			return resolved
		}
	}
}

// ResolveFilePath applies a confined FileRoot sandbox. Empty root is no
// longer unrestricted: it is a disabled filesystem policy and returns a
// clear error. Use ResolveFilePathWithMode for the explicit three-state
// policy decision.
func ResolveFilePath(root, name string) (string, error) {
	if name == "" {
		return "", errors.New("filename is empty")
	}
	if root == "" {
		return "", ErrFilesystemAccessDisabled
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("invalid file root: %w", err)
	}
	pathAbs, err := filepath.Abs(name)
	if err != nil {
		return "", fmt.Errorf("invalid filename %q: %w", name, err)
	}
	// Resolve symlinks before the containment check: a symlink inside
	// the root pointing outside must not be a clean escape (CWE-59).
	// EvalSymlinks fails when the target does not exist yet (create
	// mode), so resolve the deepest existing ancestor and reattach the
	// missing suffix. Resolving only the immediate parent would miss a
	// symlinked grandparent for a create several levels below it.
	rootAbs = resolveDeepestSymlinkedPath(rootAbs)
	pathAbs = resolveDeepestSymlinkedPath(pathAbs)
	rel, err := filepath.Rel(rootAbs, pathAbs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("filename %q escapes file root %q", name, root)
	}
	return pathAbs, nil
}

// ResolveFilePathWithMode applies the explicit filesystem access policy.
// Unrestricted paths pass through unchanged (the legacy Node-RED behavior);
// confined paths use ResolveFilePath; disabled or invalid policy states fail
// closed with the filesystem-access-disabled error.
func ResolveFilePathWithMode(mode FileAccessMode, root, name string) (string, error) {
	if name == "" {
		return "", errors.New("filename is empty")
	}
	if mode == FileAccessUnrestricted {
		return name, nil
	}
	if mode != FileAccessConfined || root == "" {
		return "", ErrFilesystemAccessDisabled
	}
	return ResolveFilePath(root, name)
}

// ResolveFilePathForHost resolves name under the host's filesystem access
// policy. It is the common enforcement point for local file/fileIn/fsIn/fsOut,
// watch, and tail paths.
func ResolveFilePathForHost(host NodeHost, name string) (string, error) {
	root := ""
	if host != nil {
		root = host.FileRootPath()
	}
	return ResolveFilePathWithMode(ResolveFileAccessMode(host), root, name)
}

// EncodeFilePayload converts message data into bytes per encoding:
// strings/[]byte pass through, other values are JSON-marshalled.
// base64/hex decode string payloads first; []byte is already binary and
// passes through unchanged even when those encodings are configured.
// Shared by the file and fsOut nodes.
func EncodeFilePayload(data interface{}, encoding string) ([]byte, error) {
	if str, ok := data.(string); ok {
		switch encoding {
		case "base64":
			decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(str))
			if err != nil {
				return nil, fmt.Errorf("file node base64 decode failed: %w", err)
			}
			return decoded, nil
		case "hex":
			decoded, err := hex.DecodeString(strings.TrimSpace(str))
			if err != nil {
				return nil, fmt.Errorf("file node hex decode failed: %w", err)
			}
			return decoded, nil
		default: // "utf8" / "none" / empty
			return []byte(str), nil
		}
	}

	raw, err := PayloadBytes(data)
	if err != nil {
		return nil, fmt.Errorf("file node cannot marshal payload: %w", err)
	}
	return raw, nil
}

// fileFilename resolves the node's target filename per the filename
// source (see FileFilenameValue), then applies the host FileRoot
// restriction. workflowID scopes "flow" context lookups; an empty
// workflowID leaves the flow namespace unscoped.
func FileFilename(configured, filenameType string, input nodestore.MessageInterface, host NodeHost, workflowID string) (string, error) {
	name, err := FileFilenameValue(configured, filenameType, input, host, workflowID)
	if err != nil {
		return "", err
	}
	return ResolveFilePathForHost(host, name)
}

// FileFilenameValue resolves the raw filename string a filename
// typedInput produces, before any FileRoot sandboxing. "msg" reads the
// message's filename property (via lookupProperty); "flow"/"global"
// read the configured value as a context key through the host's
// context store; anything else ("fixed", "", NR's "str") is the fixed
// configured filename itself.
func FileFilenameValue(configured, filenameType string, input nodestore.MessageInterface, host NodeHost, workflowID string) (string, error) {
	switch filenameType {
	case "msg":
		v, ok := LookupProperty(input, "filename")
		if !ok {
			return "", errors.New("filenameType is msg but the message has no filename property")
		}
		return fmt.Sprintf("%v", v), nil
	case ContextScopeFlow, ContextScopeGlobal:
		rc := &RuleContext{Host: host, WorkflowID: workflowID}
		v, ok := rc.ContextGet(filenameType, configured)
		if !ok {
			return "", fmt.Errorf("filenameType is %s but %q is not set in %s context", filenameType, configured, filenameType)
		}
		return fmt.Sprintf("%v", v), nil
	default:
		return configured, nil
	}
}
