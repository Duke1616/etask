package codeassist

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	"github.com/Duke1616/etask/internal/ai"
	"github.com/Duke1616/etask/internal/ai/harness"
	"github.com/samber/lo"
	"go.yaml.in/yaml/v3"
)

//go:embed skills/*/SKILL.md
var embeddedSkillsFS embed.FS

// Skill 描述一份可按需加载的领域操作手册（渐进式披露）。
type Skill struct {
	Name        string
	Description string
	WhenToUse   string
	Content     string
}

type skillFrontmatter struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
	WhenToUse   string `yaml:"when_to_use"`
}

var builtinSkills = mustLoadEmbeddedSkills()

func mustLoadEmbeddedSkills() []Skill {
	paths, err := fs.Glob(embeddedSkillsFS, "skills/*/SKILL.md")
	if err != nil {
		panic(fmt.Errorf("glob embedded skills: %w", err))
	}
	sort.Strings(paths)

	skills := make([]Skill, 0, len(paths))
	for _, p := range paths {
		raw, readErr := fs.ReadFile(embeddedSkillsFS, p)
		if readErr != nil {
			panic(fmt.Errorf("read embedded skill %s: %w", p, readErr))
		}
		skill, parseErr := parseSkillMarkdown(string(raw))
		if parseErr != nil {
			panic(fmt.Errorf("parse embedded skill %s: %w", p, parseErr))
		}
		skills = append(skills, skill)
	}
	return skills
}

func parseSkillMarkdown(raw string) (Skill, error) {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	if !strings.HasPrefix(normalized, "---\n") {
		return Skill{}, fmt.Errorf("missing YAML frontmatter")
	}
	rest := strings.TrimPrefix(normalized, "---\n")
	endIdx := strings.Index(rest, "\n---\n")
	if endIdx < 0 {
		return Skill{}, fmt.Errorf("unterminated YAML frontmatter")
	}
	frontYAML := rest[:endIdx]
	body := strings.TrimSpace(rest[endIdx+len("\n---\n"):])

	var meta skillFrontmatter
	if err := yaml.Unmarshal([]byte(frontYAML), &meta); err != nil {
		return Skill{}, fmt.Errorf("decode frontmatter: %w", err)
	}
	meta.Name = strings.TrimSpace(meta.Name)
	meta.Description = strings.TrimSpace(meta.Description)
	meta.WhenToUse = strings.TrimSpace(meta.WhenToUse)
	if meta.Name == "" || meta.Description == "" || body == "" {
		return Skill{}, fmt.Errorf("skill name, description and body are required")
	}
	return Skill{
		Name:        meta.Name,
		Description: meta.Description,
		WhenToUse:   meta.WhenToUse,
		Content:     body,
	}, nil
}

func findSkill(name string) (Skill, bool) {
	target := strings.TrimSpace(name)
	return lo.Find(builtinSkills, func(s Skill) bool {
		return strings.EqualFold(s.Name, target)
	})
}

func buildSkillListingMessage() string {
	if len(builtinSkills) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("# 可用技能（Skills）\n\n")
	sb.WriteString("以下技能手册按需加载（清单常驻，正文仅在匹配时读取）：\n")
	for _, s := range builtinSkills {
		if s.WhenToUse != "" {
			fmt.Fprintf(&sb, "- `%s`: %s — %s\n", s.Name, s.Description, s.WhenToUse)
		} else {
			fmt.Fprintf(&sb, "- `%s`: %s\n", s.Name, s.Description)
		}
	}
	sb.WriteString("\n使用要求：当任务明显匹配某个技能时，先调用 read_skill 读取完整手册再动手执行；不匹配时正常处理，不要强行套用。")
	return sb.String()
}

// newSkillStage 将极简技能清单注入系统上下文（位于固定指令之后、动态 Profile 之前）。
func newSkillStage() harness.AssemblyStage {
	listing := buildSkillListingMessage()
	return harness.StageFunc(func(_ context.Context, msgs []ai.Message) []ai.Message {
		if listing == "" {
			return msgs
		}
		return append(msgs, ai.Message{
			Role:    ai.RoleSystem,
			Content: listing,
		})
	})
}
