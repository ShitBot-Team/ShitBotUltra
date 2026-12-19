package config

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"

	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
	"gopkg.in/yaml.v3"
)

// SectionText changes only selected top-level values. All sections are validated
// together, allowing clients to rename a node and its references atomically.
// Anchors/aliases/merge keys require the source editor: replacing an anchored
// section could silently change another section or leave a dangling alias.
func SectionText(text string, sections map[string]json.RawMessage) (string, error) {
	if len(sections) == 0 {
		return "", fault.New("INVALID_INPUT", "请提供至少一个配置分区")
	}
	cfg, err := Decode([]byte(text))
	if err != nil {
		return "", fault.New("INVALID_CONFIG", err.Error())
	}
	var document yaml.Node
	if err := yaml.Unmarshal([]byte(text), &document); err != nil {
		return "", fault.New("INVALID_CONFIG", err.Error())
	}
	if len(document.Content) != 1 || document.Content[0].Kind != yaml.MappingNode || linkedYAML(&document) {
		return "", fault.New("INVALID_CONFIG", "表单编辑需要不含锚点、别名或合并键的 YAML 映射；请使用配置原文编辑")
	}
	// Keep ordering deterministic, independent of JSON/map iteration order.
	values := []struct {
		name  string
		value any
	}{
		{"connections", new([]Connection)}, {"server_groups", new([]ServerGroup)}, {"nodes", new([]Node)},
		{"routes", new([]Route)}, {"commands", new([]Command)},
		{"tasks", new([]Task)},
		{"database", &cfg.Database},
		{"binding", &cfg.Binding}, {"rendering", &cfg.Rendering},
		{"password_reset", &cfg.PasswordReset},
		{"inventory_retention_days", &cfg.InventoryRetentionDays},
		{"webui", &cfg.WebUI},
	}
	known := make(map[string]bool, len(values))
	for _, section := range values {
		known[section.name] = true
	}
	for name := range sections {
		if !known[name] {
			return "", fault.New("INVALID_INPUT", "不支持的配置分区："+name)
		}
	}
	root := document.Content[0]
	for _, section := range values {
		raw, exists := sections[section.name]
		if !exists {
			continue
		}
		if strings.TrimSpace(string(raw)) == "null" {
			return "", fault.New("INVALID_INPUT", "配置分区不能为 null")
		}
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(section.value); err != nil {
			return "", fault.New("INVALID_INPUT", section.name+" 分区格式无效："+err.Error())
		}
		if err := decoder.Decode(new(any)); err != io.EOF {
			return "", fault.New("INVALID_INPUT", "配置分区必须只有一个 JSON 值")
		}
		var replacement yaml.Node
		if err := replacement.Encode(section.value); err != nil {
			return "", err
		}
		found := false
		for i := 0; i < len(root.Content); i += 2 {
			if root.Content[i].Value == section.name {
				old := root.Content[i+1]
				replacement.HeadComment, replacement.LineComment, replacement.FootComment = old.HeadComment, old.LineComment, old.FootComment
				root.Content[i+1] = &replacement
				found = true
				break
			}
		}
		if !found {
			root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: section.name}, &replacement)
		}
	}
	var result bytes.Buffer
	encoder := yaml.NewEncoder(&result)
	encoder.SetIndent(2)
	if err := encoder.Encode(&document); err != nil {
		return "", err
	}
	if err := encoder.Close(); err != nil {
		return "", err
	}
	// Validate the actual serialized document, including cross-section references.
	if _, err := Decode(result.Bytes()); err != nil {
		return "", fault.New("INVALID_CONFIG", err.Error())
	}
	return result.String(), nil
}

func linkedYAML(node *yaml.Node) bool {
	if node.Anchor != "" || node.Kind == yaml.AliasNode || node.Tag == "!!merge" {
		return true
	}
	for _, child := range node.Content {
		if linkedYAML(child) {
			return true
		}
	}
	return false
}

// RuntimeSectionKeys returns the canonical ordered list of runtime configuration
// section keys persisted in SQL and hot-reloaded without restarting Core.
func RuntimeSectionKeys() []string {
	return []string{
		"connections",
		"server_groups",
		"nodes",
		"routes",
		"commands",
		"tasks",
		"binding",
		"rendering",
		"password_reset",
		"inventory_retention_days",
		"webui",
	}
}

// MarshalRuntimeSections encodes all 11 hot-reloadable runtime sections as JSON
// values, normalizing nil top-level slices to empty arrays so payloads are never "null".
func MarshalRuntimeSections(cfg Config) (map[string]json.RawMessage, error) {
	conns := make([]Connection, len(cfg.Connections))
	for i, c := range cfg.Connections {
		conns[i] = c
		if len(conns[i].Options) == 0 {
			conns[i].Options = nil
		}
	}
	groups := make([]ServerGroup, len(cfg.ServerGroups))
	copy(groups, cfg.ServerGroups)
	nodes := make([]Node, len(cfg.Nodes))
	for i, n := range cfg.Nodes {
		nodes[i] = n
		if nodes[i].Actions == nil {
			nodes[i].Actions = []string{}
		}
	}
	routes := make([]Route, len(cfg.Routes))
	for i, r := range cfg.Routes {
		routes[i] = r
		if routes[i].NodeIDs == nil {
			routes[i].NodeIDs = []string{}
		}
	}
	commands := make([]Command, len(cfg.Commands))
	for i, c := range cfg.Commands {
		commands[i] = c
		if commands[i].Arguments == nil {
			commands[i].Arguments = []string{}
		}
		if commands[i].Roles == nil {
			commands[i].Roles = []string{}
		}
	}
	tasks := make([]Task, len(cfg.Tasks))
	copy(tasks, cfg.Tasks)

	entries := []struct {
		key   string
		value any
	}{
		{"connections", conns},
		{"server_groups", groups},
		{"nodes", nodes},
		{"routes", routes},
		{"commands", commands},
		{"tasks", tasks},
		{"binding", cfg.Binding},
		{"rendering", cfg.Rendering},
		{"password_reset", cfg.PasswordReset},
		{"inventory_retention_days", cfg.InventoryRetentionDays},
		{"webui", cfg.WebUI},
	}
	out := make(map[string]json.RawMessage, len(entries))
	for _, entry := range entries {
		raw, err := json.Marshal(entry.value)
		if err != nil {
			return nil, err
		}
		out[entry.key] = json.RawMessage(raw)
	}
	return out, nil
}

// RuntimeSectionsEqual reports whether two configs have identical runtime sections
// (ignoring nil vs empty slices and empty Connection.Options maps).
func RuntimeSectionsEqual(a, b Config) bool {
	ma, errA := MarshalRuntimeSections(a)
	mb, errB := MarshalRuntimeSections(b)
	if errA != nil || errB != nil || len(ma) != len(mb) {
		return false
	}
	for k, va := range ma {
		vb, ok := mb[k]
		if !ok || !bytes.Equal(va, vb) {
			return false
		}
	}
	return true
}
