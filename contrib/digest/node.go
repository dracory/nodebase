// Package digest ports the node-red-contrib-crypto-js-dynamic "digest"
// node: it hashes msg.payload with the configured algorithm and writes
// the lowercase hex digest back to msg.payload.
package digest

import (
	"context"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	_ "embed"
	"encoding/hex"
	"fmt"

	"github.com/dracory/nodebase"
	nodestore "github.com/dracory/nodestore"
)

//go:embed editor.html
var editorHTML string

// init registers the digest node.
func init() {
	nodebase.MustRegisterNode(nodebase.NodeRegistration{
		Descriptor: nodebase.NodeDescriptor{
			Type:        "digest",
			Name:        "Digest",
			Description: "Creates a hex hash digest of the message payload (port of node-red-contrib-crypto-js-dynamic digest)",
			Icon:        "lock",
			Category:    "function",
			Set:         "contrib",
			Schema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"algorithm": map[string]interface{}{
						"type":    "string",
						"title":   "Algorithm",
						"enum":    []string{"MD5", "SHA1", "SHA256", "SHA384", "SHA512"},
						"default": "MD5",
					},
				},
			},
			EditorHTML: editorHTML,
		},
		Factory: factory,
	})
}

func factory(n nodestore.NodeInterface, e nodebase.NodeHost) (nodebase.NodeExecutor, error) {
	c := new(Config)
	if err := nodebase.DecodeConfig(n, c); err != nil {
		return nil, err
	}
	return NewNode(n, c), nil
}

// Config mirrors the contrib node's configuration.
type Config struct {
	Algorithm string `json:"algorithm"`
}

// Node hashes the payload with the configured algorithm.
type Node struct {
	*nodebase.BaseNode
	algorithm string
}

// NewNode creates the executor.
func NewNode(node nodestore.NodeInterface, config *Config) *Node {
	return &Node{BaseNode: nodebase.NewBaseNode(node), algorithm: config.Algorithm}
}

// Validate requires a supported algorithm (CryptoJS uppercase names).
func (n *Node) Validate() error {
	if _, ok := hashers[n.algorithm]; !ok {
		return fmt.Errorf("digest: unsupported algorithm %q", n.algorithm)
	}
	return nil
}

var hashers = map[string]func() hashWriter{
	"MD5":    func() hashWriter { return md5.New() },
	"SHA1":   func() hashWriter { return sha1.New() },
	"SHA256": func() hashWriter { return sha256.New() },
	"SHA384": func() hashWriter { return sha512.New384() },
	"SHA512": func() hashWriter { return sha512.New() },
}

type hashWriter interface {
	Write(p []byte) (int, error)
	Sum(b []byte) []byte
}

// Execute digests the payload string and replaces it with the hex
// digest. An empty payload passes through untouched (contrib parity).
func (n *Node) Execute(ctx context.Context, input nodestore.MessageInterface) (nodestore.MessageInterface, error) {
	if input == nil {
		return nil, fmt.Errorf("digest: nil input message")
	}
	h, ok := hashers[n.algorithm]
	if !ok {
		return nil, fmt.Errorf("digest: missing or unsupported algorithm %q", n.algorithm)
	}
	payload := input.GetPayload()
	if payload == nil || payload == "" {
		return input, nil
	}
	var data []byte
	switch v := payload.(type) {
	case string:
		data = []byte(v)
	case []byte:
		data = v
	default:
		data = []byte(fmt.Sprint(v))
	}
	hasher := h()
	_, _ = hasher.Write(data)
	return input.SetPayload(hex.EncodeToString(hasher.Sum(nil))), nil
}
