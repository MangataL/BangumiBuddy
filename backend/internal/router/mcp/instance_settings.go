package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/MangataL/BangumiBuddy/internal/mcpoauth"
	"github.com/MangataL/BangumiBuddy/internal/repository/viper"
)

type settingsSchema map[string]any

type settingsField struct {
	name, key, kind, description string
	children                     settingsFields
	choices                      []string
	writeOnly                    bool
	originOnly                   bool
}

type settingsFields []settingsField

func field(name, key, kind, description string) settingsField {
	return settingsField{name: name, key: key, kind: kind, description: description}
}

func secret(name, key, description string) settingsField {
	return settingsField{name: name, key: key, kind: "string", description: description, writeOnly: true}
}

func settingsObject(name, key string, children ...settingsField) settingsField {
	return settingsField{name: name, key: key, kind: "object", children: children}
}

func enumField(name, key, description string, choices ...string) settingsField {
	return settingsField{name: name, key: key, kind: "string", description: description, choices: choices}
}

type instanceSection struct {
	name   string
	fields settingsFields
	read   func(*viper.Repo) (map[string]any, error)
	update func(*viper.Repo, map[string]any) error
}

func section[T any](name viper.ComponentName, fields settingsFields, normalize func(*T), validate func(*T) error) instanceSection {
	return instanceSection{
		name: string(name), fields: fields,
		read: func(repo *viper.Repo) (map[string]any, error) {
			var config T
			if err := repo.ReadComponentConfig(name, &config); err != nil {
				return nil, err
			}
			if normalize != nil {
				normalize(&config)
			}
			data, err := json.Marshal(config)
			if err != nil {
				return nil, err
			}
			var decoded map[string]any
			decoder := json.NewDecoder(bytes.NewReader(data))
			decoder.UseNumber()
			if err := decoder.Decode(&decoded); err != nil {
				return nil, err
			}
			return fields.publicValues(decoded), nil
		},
		update: func(repo *viper.Repo, patch map[string]any) error {
			var config T
			return repo.PatchComponentConfig(name, &config, patch, func() error {
				if normalize != nil {
					normalize(&config)
				}
				if validate != nil {
					return validate(&config)
				}
				return nil
			})
		},
	}
}

func (fields settingsFields) schema(write bool) settingsSchema {
	properties := make(map[string]settingsSchema, len(fields))
	for _, f := range fields {
		if f.writeOnly && !write {
			continue
		}
		schema := settingsSchema{"type": f.kind, "description": f.description}
		switch f.kind {
		case "object":
			schema = f.children.schema(write)
		case "array":
			schema["items"] = settingsSchema{"type": "string"}
			if !write {
				schema["type"] = []string{"array", "null"}
			}
		}
		if write && f.writeOnly {
			schema["writeOnly"] = true
		}
		if write && len(f.choices) > 0 {
			schema["enum"] = f.choices
		}
		// Legacy notification options use nullable pointers.
		if !write && (f.kind == "string" || f.kind == "boolean") {
			schema["type"] = []string{f.kind, "null"}
		}
		properties[f.name] = schema
	}
	out := settingsSchema{"type": "object", "properties": properties, "additionalProperties": false}
	if write {
		out["minProperties"] = 1
	}
	return out
}

func (fields settingsFields) patch(values map[string]json.RawMessage) (map[string]any, error) {
	if len(values) == 0 {
		return nil, errors.New("请提供至少一个要更新的字段")
	}
	patch := make(map[string]any, len(values))
	for key, raw := range values {
		index := slices.IndexFunc(fields, func(f settingsField) bool { return f.name == key })
		if index < 0 {
			return nil, errors.New("设置包含未知字段，请按工具定义填写")
		}
		f := fields[index]
		value, err := f.parse(raw)
		if err != nil {
			return nil, err
		}
		patch[f.key] = value
	}
	return patch, nil
}

func (f settingsField) parse(raw json.RawMessage) (any, error) {
	invalid := errors.New("字段 " + f.name + " 的值无效，请按工具定义填写")
	if bytes.Equal(raw, []byte("null")) {
		return nil, invalid
	}
	switch f.kind {
	case "object":
		var children map[string]json.RawMessage
		if err := json.Unmarshal(raw, &children); err == nil {
			return f.children.patch(children)
		}
	case "array":
		var items []*string
		if err := json.Unmarshal(raw, &items); err == nil {
			values := make([]string, 0, len(items))
			for _, item := range items {
				if item == nil {
					return nil, invalid
				}
				values = append(values, *item)
			}
			return values, nil
		}
	case "string":
		var value string
		if err := json.Unmarshal(raw, &value); err == nil && (len(f.choices) == 0 || slices.Contains(f.choices, value)) {
			return value, nil
		}
	case "integer":
		var value int64
		if err := json.Unmarshal(raw, &value); err == nil {
			return value, nil
		}
	case "boolean":
		var value bool
		if err := json.Unmarshal(raw, &value); err == nil {
			return value, nil
		}
	}
	return nil, invalid
}

func (fields settingsFields) publicValues(config map[string]any) map[string]any {
	out := make(map[string]any, len(fields))
	for _, f := range fields {
		value, exists := config[f.name]
		if !exists || f.writeOnly {
			continue
		}
		switch v := value.(type) {
		case map[string]any:
			if f.kind != "object" {
				continue
			}
			value = f.children.publicValues(v)
		case string:
			if f.kind != "string" {
				continue
			}
			if f.originOnly && v != "" {
				if parsed := parseInstanceHTTPAddress(v); parsed != nil {
					v = parsed.Scheme + "://" + parsed.Host
				} else {
					v = "[地址已隐藏]"
				}
				value = v
			} else {
				value = redactInstanceText(v)
			}
		case []any:
			if f.kind != "array" {
				continue
			}
			items := make([]string, 0, len(v))
			for _, item := range v {
				if text, ok := item.(string); ok {
					items = append(items, redactInstanceText(text))
				}
			}
			value = items
		case bool, json.Number, nil:
		default:
			continue
		}
		out[f.name] = value
	}
	return out
}

func registerInstanceSettings(c *catalog, repo *viper.Repo) {
	definitions := instanceSections()
	sections := make(map[string]instanceSection, len(definitions))
	names := make([]string, 0, len(definitions))
	readSchemas := make([]settingsSchema, 0, len(definitions))
	writeSchemas := make([]settingsSchema, 0, len(definitions))
	for _, def := range definitions {
		names = append(names, def.name)
		sections[def.name] = def
		scoped := settingsSchema{"type": "string", "const": def.name}
		readSchemas = append(readSchemas, settingsEnvelope(scoped, def.fields.schema(false)))
		writeSchemas = append(writeSchemas, settingsEnvelope(scoped, def.fields.schema(true)))
	}

	sectionArg := settingsSchema{"type": "string", "enum": names}
	readInput := settingsEnvelope(sectionArg, nil)
	writeInput := settingsEnvelope(sectionArg, settingsSchema{"type": "object"})
	writeInput["oneOf"] = writeSchemas

	for _, op := range []struct {
		name, scope, description string
		input, output            settingsSchema
		write                    bool
	}{
		{
			name: "get_settings", scope: mcpoauth.SettingsRead,
			description: "读取指定的配置组。凭证字段已隐藏，qBittorrent 地址只显示主机和端口。",
			input:       readInput, output: settingsSchema{"type": "object", "oneOf": readSchemas},
		},
		{
			name: "update_settings", scope: mcpoauth.SettingsWrite, write: true,
			description: "更新指定配置组中的字段。省略的字段保留原值，数组字段整体替换。凭证字段只写。",
			input:       writeInput, output: settingsEnvelope(sectionArg, nil),
		},
	} {
		if _, exists := c.scopes[op.name]; exists {
			panic("duplicate MCP tool: " + op.name)
		}
		c.scopes[op.name] = op.scope
		c.server.AddTool(&mcp.Tool{
			Name: op.name, Description: op.description, InputSchema: op.input, OutputSchema: op.output,
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: !op.write, DestructiveHint: new(false)},
		}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return instanceSettingsCall(req.Params.Arguments, repo, sections, op.write), nil
		})
	}
}

func settingsEnvelope(section, settings settingsSchema) settingsSchema {
	properties := map[string]settingsSchema{"section": section}
	required := []string{"section"}
	if settings != nil {
		properties["settings"] = settings
		required = append(required, "settings")
	}
	return settingsSchema{"type": "object", "properties": properties, "required": required, "additionalProperties": false}
}

func instanceSettingsCall(raw json.RawMessage, repo *viper.Repo, sections map[string]instanceSection, write bool) *mcp.CallToolResult {
	var args map[string]json.RawMessage
	if err := json.Unmarshal(raw, &args); err != nil {
		return settingsError(errors.New("请提供有效的设置工具参数"))
	}
	numberOfArgs := 1
	if write {
		numberOfArgs = 2
	}
	var name string
	if err := json.Unmarshal(args["section"], &name); err != nil || len(args) != numberOfArgs {
		return settingsError(errors.New("请按工具定义填写 section 和参数"))
	}
	def, ok := sections[name]
	if !ok {
		return settingsError(errors.New("未知配置组，请从工具定义中的 section 选择"))
	}

	result := map[string]any{"section": name}
	if write {
		var values map[string]json.RawMessage
		if err := json.Unmarshal(args["settings"], &values); err != nil {
			return settingsError(errors.New("settings 必须是对象"))
		}
		patch, err := def.fields.patch(values)
		if err != nil {
			return settingsError(err)
		}
		if err := def.update(repo, patch); err != nil {
			var validation settingsValidationError
			if errors.As(err, &validation) {
				return settingsError(validation)
			}
			return settingsError(errors.New("保存设置失败，请检查配置和实例状态"))
		}
	} else {
		settings, err := def.read(repo)
		if err != nil {
			return settingsError(errors.New("读取设置失败"))
		}
		result["settings"] = settings
	}
	data, err := json.Marshal(result)
	if err != nil {
		return settingsError(errors.New("生成设置结果失败"))
	}
	return &mcp.CallToolResult{
		StructuredContent: json.RawMessage(data),
		Content:           []mcp.Content{&mcp.TextContent{Text: string(data)}},
	}
}

func settingsError(err error) *mcp.CallToolResult {
	result := &mcp.CallToolResult{}
	result.SetError(err)
	return result
}

type settingsValidationError string

func (e settingsValidationError) Error() string { return string(e) }
