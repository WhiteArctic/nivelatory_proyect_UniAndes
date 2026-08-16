package convert

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type Validation struct {
	Status   string
	Warnings []string
}

var markdownLink = regexp.MustCompile(`\[[^\]]*\]\(([^)]+)\)`)

func ValidateBundle(dir string) (Validation, error) {
	for _, required := range []string{"index.md", "log.md"} {
		info, err := os.Stat(filepath.Join(dir, required))
		if err != nil || info.IsDir() {
			return Validation{}, fmt.Errorf("invalid bundle: required %s is missing", required)
		}
	}
	files, err := AllFiles(dir)
	if err != nil {
		return Validation{}, err
	}
	concepts := 0
	known := map[string]bool{}
	for _, f := range files {
		known[f] = true
		if strings.HasSuffix(f, ".md") && f != "index.md" && f != "log.md" {
			concepts++
		}
	}
	if concepts == 0 {
		return Validation{}, fmt.Errorf("invalid bundle: at least one concept document is required")
	}
	index, err := os.ReadFile(filepath.Join(dir, "index.md"))
	if err != nil {
		return Validation{}, err
	}
	links := markdownLink.FindAllStringSubmatch(string(index), -1)
	if len(links) == 0 {
		return Validation{}, fmt.Errorf("invalid bundle: index.md must link to at least one concept")
	}
	for _, m := range links {
		target := strings.TrimSpace(m[1])
		if target == "" || strings.Contains(target, "://") || strings.HasPrefix(target, "/") || strings.Contains(target, "\\") || strings.Contains(target, "..") {
			return Validation{}, fmt.Errorf("invalid bundle: unsafe index link %q", target)
		}
		if !known[target] {
			return Validation{}, fmt.Errorf("invalid bundle: index link target %q does not exist", target)
		}
	}
	warnings := []string{}
	for _, file := range files {
		if !strings.HasSuffix(file, ".md") || file == "index.md" || file == "log.md" {
			continue
		}
		content, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			return Validation{}, err
		}
		lines := strings.Split(strings.TrimSpace(string(content)), "\n")
		if len(lines) <= 1 || strings.TrimSpace(strings.Join(lines[1:], "\n")) == "" {
			warnings = append(warnings, fmt.Sprintf("concept %s has no body content", file))
		}
	}
	status := "valid"
	if len(warnings) > 0 {
		status = "valid_with_warnings"
	}
	return Validation{Status: status, Warnings: warnings}, nil
}

func AppendValidationToLog(dir string, validation Validation) error {
	status := "- Resultado: válido\n"
	if validation.Status == "valid_with_warnings" {
		status = "- Resultado: válido con advertencias\n"
		for _, warning := range validation.Warnings {
			status += fmt.Sprintf("- Advertencia: %s\n", warning)
		}
	}
	file := filepath.Join(dir, "log.md")
	f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0640)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString("\n## Resultado de validación\n\n" + status)
	return err
}
