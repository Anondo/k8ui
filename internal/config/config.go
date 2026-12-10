// Package config reads and writes k8ui's settings file: ~/.k8ui/config.yaml, or %AppData%\k8ui\config.yaml on Windows.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"

	yaml3 "go.yaml.in/yaml/v3"
	"sigs.k8s.io/yaml"
)

// Config is k8ui's saved settings.
type Config struct {
	Theme string `json:"theme,omitempty"`
}

// Seams for tests: where home and the Windows config folder are, and which OS this is.
var (
	userHome      = os.UserHomeDir
	userConfigDir = os.UserConfigDir
	goos          = runtime.GOOS
)

// Path is where the settings file lives.
func Path() (string, error) {

	if goos == "windows" {
		dir, err := userConfigDir()
		if err != nil {
			return "", fmt.Errorf("can't find the settings folder: %v", err)
		}
		return filepath.Join(dir, "k8ui", "config.yaml"), nil
	}

	home, err := userHome()
	if err != nil {
		return "", fmt.Errorf("can't find your home folder: %v", err)
	}
	return filepath.Join(home, ".k8ui", "config.yaml"), nil
}

// Load reads the settings; a missing file is empty settings, not an error. Errors don't name the file: callers do, as Path says.
func Load() (Config, error) {

	var c Config

	path, err := Path()
	if err != nil {
		return c, err
	}

	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, fmt.Errorf("can't be read: %w", reason(err))
	}

	if err := yaml.Unmarshal(b, &c); err != nil {
		return Config{}, invalid(err)
	}
	return c, nil
}

// SaveTheme records the theme in the settings file, changing only its theme line: other settings, their order and comments stay.
func SaveTheme(name string) error {

	path, err := Path()
	if err != nil {
		return err
	}

	var doc yaml3.Node
	old, err := os.ReadFile(path)
	if err == nil {
		if err := yaml3.Unmarshal(old, &doc); err != nil {
			return invalid(err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("can't be read: %w", reason(err))
	}

	empty := doc.Kind == 0
	settings, err := mapping(&doc)
	if err != nil {
		return err
	}
	setKey(settings, "theme", name)

	// An empty or comment-only file has no document to edit (the parser drops its comments): add the line after them.
	var out bytes.Buffer
	if empty && len(bytes.TrimSpace(old)) > 0 {
		out.Write(old)
		if !bytes.HasSuffix(old, []byte("\n")) {
			out.WriteByte('\n')
		}
	}
	enc := yaml3.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("can't be written: %w", reason(err))
	}
	if err := os.WriteFile(path, out.Bytes(), 0o600); err != nil {
		return fmt.Errorf("can't be written: %w", reason(err))
	}
	return nil
}

// mapping returns the document's top-level settings, making them in an empty or comment-only file.
func mapping(doc *yaml3.Node) (*yaml3.Node, error) {

	if doc.Kind == 0 {
		doc.Kind = yaml3.DocumentNode
	}
	if len(doc.Content) == 0 {
		doc.Content = []*yaml3.Node{{Kind: yaml3.MappingNode, Tag: "!!map"}}
	}

	m := doc.Content[0]
	if m.Kind == yaml3.ScalarNode && m.Tag == "!!null" {
		*m = yaml3.Node{Kind: yaml3.MappingNode, Tag: "!!map", HeadComment: m.HeadComment, LineComment: m.LineComment, FootComment: m.FootComment}
	}
	if m.Kind != yaml3.MappingNode {
		return nil, errors.New("isn't a list of settings (key: value lines)")
	}
	return m, nil
}

// setKey sets key to a string value in m, adding it at the end if it isn't there.
func setKey(m *yaml3.Node, key, value string) {

	val := &yaml3.Node{Kind: yaml3.ScalarNode, Tag: "!!str", Value: value, Style: quoting(value)}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			val.LineComment = m.Content[i+1].LineComment
			m.Content[i+1] = val
			return
		}
	}
	m.Content = append(m.Content, &yaml3.Node{Kind: yaml3.ScalarNode, Tag: "!!str", Value: key}, val)
}

// quoting quotes a value that Load's YAML 1.1 reader wouldn't read back as the same text, such as yes or 1.0.
func quoting(value string) yaml3.Style {
	var got map[string]any
	if err := yaml.Unmarshal([]byte("v: "+value), &got); err == nil && got["v"] == value {
		return 0
	}
	return yaml3.DoubleQuotedStyle
}

// invalid says the file isn't valid YAML, with the line if the parser gave one.
func invalid(err error) error {
	if m := yamlLine.FindString(err.Error()); m != "" {
		return fmt.Errorf("isn't valid YAML (%s)", m)
	}
	return errors.New("isn't valid YAML")
}

// yamlLine finds "line N" in a YAML parser's error.
var yamlLine = regexp.MustCompile(`line \d+`)

// reason drops the file name from a file error, as callers name the file themselves.
func reason(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}
