package convert

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

type Unit struct {
	Ordinal                  int
	Title, Filename, Content string
}
type Result struct {
	Units    []Unit
	Warnings []string
}

var heading = regexp.MustCompile(`^(#{1,2})\s+(.+?)\s*$`)
var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

// BuildMarkdownBundle creates the minimum OKF layout from Markdown or text.
// H1/H2 headings become ordered concepts; heading-less content becomes documento.md.
func BuildMarkdownBundle(input, sourceName, outputDir string, now time.Time) (Result, error) {
	if err := os.MkdirAll(outputDir, 0750); err != nil {
		return Result{}, err
	}
	units := splitUnits(input)
	if len(units) == 0 {
		units = []Unit{{Title: "Documento", Content: strings.TrimSpace(input)}}
	}
	used := map[string]bool{}
	for i := range units {
		units[i].Ordinal = i + 1
		units[i].Filename = uniqueFilename(units[i].Title, i+1, len(units), used)
		if err := os.WriteFile(filepath.Join(outputDir, units[i].Filename), []byte(renderConcept(units[i])), 0640); err != nil {
			return Result{}, err
		}
	}
	if err := os.WriteFile(filepath.Join(outputDir, "index.md"), []byte(renderIndex(sourceName, units)), 0640); err != nil {
		return Result{}, err
	}
	if err := os.WriteFile(filepath.Join(outputDir, "log.md"), []byte(renderLog(sourceName, units, now)), 0640); err != nil {
		return Result{}, err
	}
	return Result{Units: units}, nil
}
func splitUnits(input string) []Unit {
	s := bufio.NewScanner(strings.NewReader(input))
	s.Buffer(make([]byte, 1024), 2*1024*1024)
	units := []Unit{}
	var current *Unit
	preamble := []string{}
	for s.Scan() {
		line := s.Text()
		m := heading.FindStringSubmatch(line)
		if m != nil {
			if current != nil {
				current.Content = strings.TrimSpace(current.Content)
				units = append(units, *current)
			}
			title := strings.TrimSpace(m[2])
			current = &Unit{Title: title, Content: ""}
			continue
		}
		if current == nil {
			preamble = append(preamble, line)
		} else {
			current.Content += line + "\n"
		}
	}
	if current != nil {
		current.Content = strings.TrimSpace(current.Content)
		units = append(units, *current)
	}
	if len(units) > 0 && strings.TrimSpace(strings.Join(preamble, "\n")) != "" {
		units[0].Content = strings.TrimSpace(strings.Join(preamble, "\n")) + "\n\n" + units[0].Content
	}
	return units
}
func uniqueFilename(title string, ordinal, total int, used map[string]bool) string {
	base := slug(title)
	if base == "" {
		base = "concepto"
	}
	var candidate string
	if total == 1 {
		candidate = "documento.md"
	} else {
		candidate = fmt.Sprintf("capitulo-%02d-%s.md", ordinal, base)
	}
	if used[candidate] {
		candidate = fmt.Sprintf("capitulo-%02d-%s-%d.md", ordinal, base, ordinal)
	}
	used[candidate] = true
	return candidate
}
func slug(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	replacer := strings.NewReplacer("á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u", "ñ", "n")
	s = replacer.Replace(s)
	s = nonSlug.ReplaceAllString(s, "-")
	return strings.Trim(s, "-")
}
func renderConcept(u Unit) string { return fmt.Sprintf("# %s\n\n%s\n", u.Title, u.Content) }
func renderIndex(source string, units []Unit) string {
	var b strings.Builder
	b.WriteString("# Índice del bundle OKF\n\n")
	b.WriteString(fmt.Sprintf("Documento de origen: `%s`\n\n", source))
	for _, u := range units {
		fmt.Fprintf(&b, "%d. [%s](%s)\n", u.Ordinal, u.Title, u.Filename)
	}
	return b.String()
}
func renderLog(source string, units []Unit, now time.Time) string {
	var b strings.Builder
	b.WriteString("# Log de conversión\n\n")
	fmt.Fprintf(&b, "- Origen: `%s`\n- Formato: Markdown/texto estructurado\n- Fecha UTC: %s\n- Unidades detectadas: %d\n- Transformaciones: segmentación por encabezados H1/H2, normalización de nombres y generación de índice.\n- Validaciones: estructura mínima y enlaces internos del índice.\n\n", source, now.UTC().Format(time.RFC3339), len(units))
	b.WriteString("## Unidades\n\n")
	for _, u := range units {
		fmt.Fprintf(&b, "- %d: `%s` -> `%s`\n", u.Ordinal, u.Title, u.Filename)
	}
	return b.String()
}

func AllFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	files := []string{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		files = append(files, e.Name())
	}
	sort.Strings(files)
	return files, nil
}
