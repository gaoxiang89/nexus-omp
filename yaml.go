package main

import (
	"bytes"
	"fmt"
	"math"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

type costInfo struct {
	Input      float64
	Output     float64
	CacheRead  float64
	CacheWrite float64
}

type modelInfo struct {
	ID            string
	Name          string
	Reasoning     bool
	Input         []string
	ContextWindow int64
	MaxTokens     int64
	Cost          *costInfo
}

type yamlPair struct {
	key   string
	value *yaml.Node
}

func newScalar(value string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
}

func newQuotedScalar(value string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value, Style: yaml.SingleQuotedStyle}
}

func newInt(value int64) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.FormatInt(value, 10)}
}

func newFloat(value float64) *yaml.Node {
	if value == math.Trunc(value) && math.Abs(value) < 1e15 {
		return newInt(int64(value))
	}
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!float", Value: strconv.FormatFloat(value, 'f', -1, 64)}
}

func newBool(value bool) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: strconv.FormatBool(value)}
}

func newMap(pairs ...yamlPair) *yaml.Node {
	node := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	for _, pair := range pairs {
		node.Content = append(node.Content, newScalar(pair.key), pair.value)
	}
	return node
}

func newStringSeq(items []string) *yaml.Node {
	node := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, item := range items {
		node.Content = append(node.Content, newScalar(item))
	}
	return node
}

func modelNode(model modelInfo) *yaml.Node {
	pairs := []yamlPair{
		{"id", newScalar(model.ID)},
		{"name", newScalar(model.Name)},
		{"reasoning", newBool(model.Reasoning)},
		{"input", newStringSeq(model.Input)},
		{"contextWindow", newInt(model.ContextWindow)},
		{"maxTokens", newInt(model.MaxTokens)},
	}
	if model.Cost != nil {
		pairs = append(pairs, yamlPair{"cost", newMap(
			yamlPair{"input", newFloat(model.Cost.Input)},
			yamlPair{"output", newFloat(model.Cost.Output)},
			yamlPair{"cacheRead", newFloat(model.Cost.CacheRead)},
			yamlPair{"cacheWrite", newFloat(model.Cost.CacheWrite)},
		)})
	}
	pairs = append(pairs, yamlPair{"compat", newMap(
		yamlPair{"promptCacheSessionHeader", newScalar("x-session-affinity")},
	)})
	return newMap(pairs...)
}

func parseYAMLDoc(text string) (*yaml.Node, error) {
	if strings.TrimSpace(text) == "" {
		return &yaml.Node{
			Kind:    yaml.DocumentNode,
			Content: []*yaml.Node{newMap()},
		}, nil
	}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return nil, err
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return nil, fmt.Errorf("YAML document is empty")
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("YAML must contain a map at the top level")
	}
	return &doc, nil
}

func docRoot(doc *yaml.Node) *yaml.Node {
	return doc.Content[0]
}

func encodeYAMLDoc(doc *yaml.Node) (string, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return "", err
	}
	if err := enc.Close(); err != nil {
		return "", err
	}
	return strings.TrimRight(buf.String(), "\n") + "\n", nil
}

func mapIndex(m *yaml.Node, key string) int {
	if m == nil || m.Kind != yaml.MappingNode {
		return -1
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Kind == yaml.ScalarNode && m.Content[i].Value == key {
			return i
		}
	}
	return -1
}

func getNode(root *yaml.Node, keys ...string) *yaml.Node {
	current := root
	for _, key := range keys {
		if current == nil || current.Kind != yaml.MappingNode {
			return nil
		}
		idx := mapIndex(current, key)
		if idx < 0 {
			return nil
		}
		current = current.Content[idx+1]
	}
	return current
}

func ensureMap(root *yaml.Node, keys ...string) *yaml.Node {
	current := root
	for _, key := range keys {
		idx := mapIndex(current, key)
		if idx >= 0 && current.Content[idx+1].Kind == yaml.MappingNode {
			current = current.Content[idx+1]
			continue
		}
		node := newMap()
		if idx >= 0 {
			current.Content[idx+1] = node
		} else {
			current.Content = append(current.Content, newScalar(key), node)
		}
		current = node
	}
	return current
}

func setNode(root *yaml.Node, value *yaml.Node, keys ...string) {
	if len(keys) == 0 {
		return
	}
	parent := ensureMap(root, keys[:len(keys)-1]...)
	last := keys[len(keys)-1]
	if idx := mapIndex(parent, last); idx >= 0 {
		parent.Content[idx+1] = value
		return
	}
	parent.Content = append(parent.Content, newScalar(last), value)
}

func deleteKey(root *yaml.Node, keys ...string) bool {
	if len(keys) == 0 {
		return false
	}
	parent := getNode(root, keys[:len(keys)-1]...)
	if parent == nil || parent.Kind != yaml.MappingNode {
		return false
	}
	idx := mapIndex(parent, keys[len(keys)-1])
	if idx < 0 {
		return false
	}
	parent.Content = append(parent.Content[:idx], parent.Content[idx+2:]...)
	return true
}

func scalarValue(node *yaml.Node) string {
	if node == nil || node.Kind != yaml.ScalarNode {
		return ""
	}
	return node.Value
}

func isMapNode(node *yaml.Node) bool {
	return node != nil && node.Kind == yaml.MappingNode
}

func isSeqNode(node *yaml.Node) bool {
	return node != nil && node.Kind == yaml.SequenceNode
}

func nodeModelID(node *yaml.Node) string {
	if !isMapNode(node) {
		return ""
	}
	return scalarValue(getNode(node, "id"))
}
