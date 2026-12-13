package codeassist

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Duke1616/etask/internal/ai"
	"github.com/Duke1616/etask/internal/ai/harness"
	"github.com/samber/lo"
)

const readSkillToolName = "read_skill"

// Skill 描述一份可按需加载的领域操作手册（渐进式披露）。
type Skill struct {
	Name        string
	Description string
	WhenToUse   string
	Content     string
}

var builtinSkills = []Skill{
	{
		Name:        "etask-script-migration",
		Description: "etask 新版脚本运行契约与旧脚本迁移规范",
		WhenToUse:   "将使用 $1/$2、sys.argv 或旧环境变量的 Shell/Python 脚本迁移到 etask 新协议时使用",
		Content: `# etask 脚本运行契约与迁移指南

1. **输入参数与变量读取**
   - Shell：从 $ETASK_ARGS_FILE 读取参数 JSON；环境变量已自动注入，也可 source "$ETASK_SHELL_ENV_FILE"。
   - Python：从 os.environ["ETASK_ARGS_FILE"] 与 os.environ["ETASK_VARIABLES_FILE"] 读取 JSON（变量列表元素含 key、value 字段）。
   - 严禁继续依赖位置参数 $1/$2 或 sys.argv[1]/sys.argv[2]。

2. **公共与租户依赖**
   - SYSTEM 层 Python 公共库统一使用 etask 命名空间导入；Shell 公共库位于 $ETASK_SYSTEM_ROOT。
   - 租户制品库使用具名命名空间或 $ETASK_DEPENDENCIES_ROOT。

3. **结构化结果输出**
   - 必须通过 EWORK_RESULT_FD 封装输出结构化结果，避免仅靠 stdout 文本正则解析。
   - 迁移时保留原有业务校验、重试与异常处理逻辑，不得改变原有成功/失败判定语义。`,
	},
	{
		Name:        "ansible-playbook-guide",
		Description: "Ansible Playbook 项目结构、FQCN 与凭据安全规范",
		WhenToUse:   "编写、修改或审阅 Ansible Playbook、Role、Inventory 及 ansible.cfg 时使用",
		Content: `# Ansible 项目开发与安全规范

1. **项目调研顺序**
   - 优先定位并读取 ansible.cfg、入口 Playbook（如 site.yml）、inventory 及相关 Role 的 tasks/main.yml、defaults/main.yml。

2. **编写规范**
   - 所有模块必须使用完整限定名 FQCN（如 ansible.builtin.copy、ansible.builtin.template、ansible.builtin.systemd）。
   - 保持现有目录层级、Role 拆分粒度与变量命名风格一致，确保 task 具备幂等性。

3. **凭据安全红线**
   - 严禁在任何 Playbook、vars 或配置文件中硬编码密码、Token、私钥明文。
   - 敏感凭据统一使用 credential_ref 或 etask_credential_ref 引用。`,
	},
	{
		Name:        "code-security-review",
		Description: "运维脚本安全性、并发健壮性与可靠性审阅清单",
		WhenToUse:   "用户要求对脚本或项目做安全审查、风险排查或稳定性评估时使用",
		Content: `# 运维脚本安全与可靠性审阅清单

1. **输入与注入防护**：检查未加引号的 Shell 变量扩展（"$var"）、命令拼接注入（eval / sh -c）、以及未校验的文件路径遍历。
2. **凭据与脱敏**：检查日志打印是否可能泄露 Token、密码、私钥或数据库连接串。
3. **资源与超时控制**：检查网络请求、外部命令及文件读写是否设置了合理超时，异常退出时是否清理临时文件或释放锁。
4. **错误传播**：Shell 脚本是否开启 set -euo pipefail（或显式检查关键命令退出码），Python 是否避免裸 except 吞掉致命错误。`,
	},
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
		fmt.Fprintf(&sb, "- **%s**: %s（适用场景：%s）\n", s.Name, s.Description, s.WhenToUse)
	}
	sb.WriteString("\n使用要求：当任务明显匹配某个技能时，先调用 read_skill 读取完整手册再动手执行；不匹配时正常处理，不要强行套用。")
	return sb.String()
}

type readSkillTool struct {
	messageID int64
	emit      EventEmitter
}

func (t *readSkillTool) Name() string { return readSkillToolName }
func (t *readSkillTool) Description() string {
	return "按技能名称读取完整的领域操作手册正文。在任务匹配可用技能清单时调用。"
}
func (t *readSkillTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"name": map[string]any{
				"type":        "string",
				"description": "可用技能清单中的技能名称（如 etask-script-migration）",
			},
		},
		"required": []string{"name"}, "additionalProperties": false,
	}
}
func (t *readSkillTool) IsReadOnly() bool        { return true }
func (t *readSkillTool) IsConcurrencySafe() bool { return true }
func (t *readSkillTool) ReturnDirectly() bool    { return false }

func (t *readSkillTool) Execute(_ context.Context, arguments string) (string, error) {
	var args struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal([]byte(arguments), &args); err != nil || strings.TrimSpace(args.Name) == "" {
		return `{"error":"invalid skill name"}`, nil
	}
	skill, ok := findSkill(args.Name)
	if !ok {
		return fmt.Sprintf(`{"error":"unknown skill: %s"}`, strings.TrimSpace(args.Name)), nil
	}
	if err := t.emit(StreamEvent{
		Type: StreamEventTypeProgress, MessageID: t.messageID, Text: "正在加载技能：" + skill.Name,
	}); err != nil {
		return "", harness.ErrFatalTool{Err: err}
	}
	return skill.Content, nil
}

// skillStage 将极简技能清单注入系统上下文（位于固定指令之后、动态 Profile 之前）。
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
