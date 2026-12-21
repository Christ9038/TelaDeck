package skills

// The agent skills have to cover everything TelaDeck can do. These tests read
// the places where a capability is declared (the schema, the routes, the pages,
// the beginner features) and fail when a skill does not mention it, so a new
// flag, route or page cannot ship without the skills learning about it.
//
//	UPDATE_SKILLS=1 go test ./skills     rewrites the generated parameter reference

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"teladeck/internal/schema"
)

const root = ".."

func read(t *testing.T, path ...string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(path...))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func skillDirs(t *testing.T) []string {
	t.Helper()
	ents, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range ents {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out
}

// everything is the text of every skill file, for "is it mentioned" checks.
func everything(t *testing.T) string {
	t.Helper()
	var sb strings.Builder
	filepath.Walk(".", func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && (strings.HasSuffix(p, ".md") || strings.HasSuffix(p, ".py")) {
			b, _ := os.ReadFile(p)
			sb.Write(b)
			sb.WriteString("\n")
		}
		return nil
	})
	return sb.String()
}

type richField struct {
	K      string      `json:"k"`
	G      string      `json:"g"`
	T      string      `json:"t"`
	O      []string    `json:"o"`
	D      string      `json:"d"`
	Min    *float64    `json:"min"`
	Max    *float64    `json:"max"`
	Repeat bool        `json:"repeat"`
	Dir    string      `json:"dir"`
	Adv    bool        `json:"adv"`
	L      [2]string   `json:"l"`
	H      [2]string   `json:"h"`
	Extra  interface{} `json:"-"`
}

func generateFlags(t *testing.T) string {
	t.Helper()
	var doc struct {
		TelaVersion string               `json:"telaVersion"`
		Groups      map[string][2]string `json:"groups"`
		QuantParts  map[string][]string  `json:"quantParts"`
		Render      []richField          `json:"render"`
		Refmod      []richField          `json:"refmod"`
		Quantize    []richField          `json:"quantize"`
		Enhance     []richField          `json:"enhance"`
		Pull        []richField          `json:"pull"`
		Env         []struct {
			K string    `json:"k"`
			L [2]string `json:"l"`
		} `json:"env"`
	}
	if err := json.Unmarshal(schema.Raw, &doc); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Parameter reference\n\n")
	fmt.Fprintf(&b, "Generated from TelaDeck's schema for tela %s. Do not edit by hand: run `UPDATE_SKILLS=1 go test ./skills`.\n\n", doc.TelaVersion)
	fmt.Fprintf(&b, "Every key below is a field of `params` in `POST /api/jobs` with the job `type` of its section. "+
		"Values are strings (numbers and booleans are accepted and converted); a list field takes a JSON array. "+
		"`on|off` flags take `\"on\"` or `\"off\"`. Unset fields use tela's own default. "+
		"`file` fields take a path on the server (upload with `POST /api/files` first). Fields marked *advanced* only show up in the Advanced and Expert UI, the API accepts all of them.\n\n")
	section := func(title, typ string, fields []richField) {
		fmt.Fprintf(&b, "## %s (`type: %q`)\n\n", title, typ)
		groups := map[string][]richField{}
		var order []string
		for _, f := range fields {
			g := f.G
			if g == "" {
				g = "advanced"
			}
			if _, ok := groups[g]; !ok {
				order = append(order, g)
			}
			groups[g] = append(groups[g], f)
		}
		for _, g := range order {
			name := g
			if n, ok := doc.Groups[g]; ok {
				name = n[0]
			}
			if g == "hidden" {
				name = "Built by the page (set directly through the API)"
			}
			fmt.Fprintf(&b, "### %s\n\n| key | type | meaning |\n|---|---|---|\n", name)
			for _, f := range groups[g] {
				ty := f.T
				if len(f.O) > 0 {
					ty = "one of " + strings.Join(f.O, " \\| ")
				}
				if f.Repeat {
					ty += " (list)"
				}
				if f.Min != nil || f.Max != nil {
					lo, hi := "", ""
					if f.Min != nil {
						lo = fmt.Sprint(*f.Min)
					}
					if f.Max != nil {
						hi = fmt.Sprint(*f.Max)
					}
					ty += fmt.Sprintf(" [%s..%s]", lo, hi)
				}
				if f.Dir != "" {
					ty += " in `" + f.Dir + "/`"
				}
				if f.D != "" {
					ty += fmt.Sprintf(", default `%s`", f.D)
				}
				mean := f.L[0]
				if f.H[0] != "" {
					mean += ". " + f.H[0]
				}
				if f.Adv {
					mean += " *(advanced)*"
				}
				fmt.Fprintf(&b, "| `%s` | %s | %s |\n", f.K, ty, strings.ReplaceAll(mean, "|", "\\|"))
			}
			b.WriteString("\n")
		}
	}
	section("Generate pictures and videos", "render", doc.Render)
	section("Reference modules", "refmod", doc.Refmod)
	section("Quantize a model", "quantize", doc.Quantize)
	section("Upscale and interpolate", "enhance", doc.Enhance)
	section("Download a recipe (tela pull)", "pull", doc.Pull)

	b.WriteString("## `quant` parts\n\n`quant` takes `part=type` entries, for example `dit=int8`.\n\n| part | types |\n|---|---|\n")
	var parts []string
	for p := range doc.QuantParts {
		parts = append(parts, p)
	}
	sort.Strings(parts)
	for _, p := range parts {
		fmt.Fprintf(&b, "| `%s` | %s |\n", p, strings.Join(doc.QuantParts[p], ", "))
	}
	b.WriteString("\n## Server environment (Settings page, `PUT /api/settings`)\n\n| variable | meaning |\n|---|---|\n")
	for _, e := range doc.Env {
		fmt.Fprintf(&b, "| `%s` | %s |\n", e.K, e.L[0])
	}
	return b.String()
}

func TestFlagsReferenceIsCurrent(t *testing.T) {
	want := generateFlags(t)
	path := filepath.Join("teladeck", "reference", "flags.md")
	if os.Getenv("UPDATE_SKILLS") != "" {
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if got := read(t, path); got != want {
		t.Fatal("skills/teladeck/reference/flags.md is out of date with schema.json: run UPDATE_SKILLS=1 go test ./skills")
	}
}

func TestEveryRouteIsDocumented(t *testing.T) {
	doc := read(t, "teladeck", "reference", "api.md")
	re := regexp.MustCompile(`HandleFunc\("([A-Z]+ /[^"]*)"`)
	files, _ := filepath.Glob(filepath.Join(root, "internal", "api", "*.go"))
	n := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		for _, m := range re.FindAllStringSubmatch(read(t, f), -1) {
			n++
			if !strings.Contains(doc, "`"+m[1]+"`") {
				t.Errorf("route %s is not in skills/teladeck/reference/api.md as `%s`", m[1], m[1])
			}
		}
	}
	if n < 40 {
		t.Fatalf("found only %d routes; the pattern must have stopped matching", n)
	}
}

// The pages of the web UI, the beginner features and the recipes each need a
// `page:`, `feature:` or `recipe:` marker in some skill.
func TestEveryPageFeatureAndRecipeIsCovered(t *testing.T) {
	all := everything(t)
	need := map[string]bool{}
	main := read(t, root, "web", "src", "main.tsx")
	for _, m := range regexp.MustCompile(`\['/([a-z]+)', '([a-z]+)'`).FindAllStringSubmatch(main, -1) {
		need["page:"+m[2]] = true
	}
	presets := read(t, root, "web", "src", "presets.ts")
	feat := regexp.MustCompile(`export type Feature = ([^\n]+)`).FindStringSubmatch(presets)
	if feat == nil {
		t.Fatal("Feature type not found in presets.ts")
	}
	for _, m := range regexp.MustCompile(`'([a-z0-9]+)'`).FindAllStringSubmatch(feat[1], -1) {
		need["feature:"+m[1]] = true
	}
	rec := regexp.MustCompile(`(?s)export const recipes[^=]*= \[(.*?)\n\]`).FindStringSubmatch(presets)
	if rec == nil {
		t.Fatal("recipes not found in presets.ts")
	}
	for _, m := range regexp.MustCompile(`\n\s*\['([A-Za-z0-9]+)',`).FindAllStringSubmatch(rec[1], -1) {
		need["recipe:"+m[1]] = true
	}
	// Pages that are not in the pages list.
	for _, k := range []string{"page:simple", "page:generate"} {
		need[k] = true
	}
	if len(need) < 20 {
		t.Fatalf("only %d capabilities found; a pattern must have stopped matching", len(need))
	}
	for k := range need {
		if !strings.Contains(all, "`"+k+"`") {
			t.Errorf("no skill covers `%s`: add it to the \"Covers\" line of the skill that explains it", k)
		}
	}
}

func TestSkillFiles(t *testing.T) {
	dirs := skillDirs(t)
	if len(dirs) < 6 {
		t.Fatalf("expected the hub and five topic skills, found %v", dirs)
	}
	for _, d := range dirs {
		text := read(t, d, "SKILL.md")
		m := regexp.MustCompile(`(?s)\A---\nname: ([a-z0-9-]+)\ndescription: (.+?)\n---\n`).FindStringSubmatch(text)
		if m == nil {
			t.Errorf("%s/SKILL.md needs front matter with name and description", d)
			continue
		}
		if m[1] != d {
			t.Errorf("%s/SKILL.md names itself %q", d, m[1])
		}
		if len(m[2]) > 1000 {
			t.Errorf("%s: description is %d characters, keep it under 1000", d, len(m[2]))
		}
	}
}

// ```json render … ``` blocks in the skills are job parameters; they must stay
// valid. Placeholders such as <clip> are replaced with a file-looking value.
func TestRecipesValidate(t *testing.T) {
	block := regexp.MustCompile("(?s)```json (render|enhance|refmod|quantize)\n(.*?)\n```")
	n := 0
	filepath.Walk(".", func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(p, ".md") {
			return nil
		}
		for _, m := range block.FindAllStringSubmatch(read(t, p), -1) {
			n++
			var params schema.Params
			if err := json.Unmarshal([]byte(m[2]), &params); err != nil {
				t.Errorf("%s: a %s recipe is not valid JSON: %v\n%s", p, m[1], err, m[2])
				continue
			}
			if err := schema.Validate(m[1], params); err != nil {
				t.Errorf("%s: a %s recipe does not validate: %v\n%s", p, m[1], err, m[2])
			}
		}
		return nil
	})
	if n < 15 {
		t.Fatalf("only %d recipes found; the fences must have changed", n)
	}
}

func TestHelperCommandsAreDocumented(t *testing.T) {
	py := read(t, "teladeck", "teladeck.py")
	hub := read(t, "teladeck", "SKILL.md")
	for _, m := range regexp.MustCompile(`add_parser\("([a-z-]+)"`).FindAllStringSubmatch(py, -1) {
		if !strings.Contains(hub, "teladeck.py "+m[1]) {
			t.Errorf("helper command %q is not shown in teladeck/SKILL.md as `teladeck.py %s`", m[1], m[1])
		}
	}
}
