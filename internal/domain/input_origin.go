package domain

// InputSource 是执行输入来源，序列化值用于历史快照和 API。
type InputSource string

const (
	InputSourceRunnerDefault    InputSource = "RUNNER_DEFAULT"
	InputSourceTaskSnapshot     InputSource = "TASK_SNAPSHOT"
	InputSourceBinding          InputSource = "BINDING"
	InputSourceManualOverride   InputSource = "MANUAL_OVERRIDE"
	InputSourceScheduleOverride InputSource = "SCHEDULE_OVERRIDE"
	InputSourceWorkflowInput    InputSource = "WORKFLOW_INPUT"
	InputSourceRequestInput     InputSource = "REQUEST_INPUT"
	InputSourceGlobalVariable   InputSource = "GLOBAL_VARIABLE"
	InputSourceRunnerVariable   InputSource = "RUNNER_VARIABLE"
	InputSourceTaskVariable     InputSource = "TASK_VARIABLE"
	InputSourceBindingVariable  InputSource = "BINDING_VARIABLE"
	InputSourceRequestVariable  InputSource = "REQUEST_VARIABLE"
)

func (s InputSource) String() string { return string(s) }

func (s InputSource) IsValid() bool {
	return s.Label() != ""
}

// Label 将历史快照中的具体来源归到执行详情使用的展示类别。
func (s InputSource) Label() string {
	switch s {
	case InputSourceRunnerDefault:
		return "默认参数"
	case InputSourceTaskSnapshot, InputSourceTaskVariable:
		return "任务配置"
	case InputSourceBinding, InputSourceBindingVariable:
		return "绑定解析"
	case InputSourceWorkflowInput, InputSourceRequestInput, InputSourceRequestVariable:
		return "本次传入"
	case InputSourceManualOverride:
		return "手动覆盖"
	case InputSourceScheduleOverride:
		return "调度覆盖"
	case InputSourceGlobalVariable:
		return "全局变量"
	case InputSourceRunnerVariable:
		return "私有变量"
	default:
		return ""
	}
}

// InputOrigin 记录执行输入的生效来源与覆盖链，不保存被替换的值。
type InputOrigin struct {
	Source     InputSource `json:"source"`
	Overridden bool        `json:"overridden,omitempty"`
	// Chain 从低到高记录该输入经历过的来源，最后一项是当前来源。
	Chain []InputSource `json:"chain,omitempty"`
}

type ParameterOrigins struct {
	Parameters map[string]InputOrigin `json:"parameters,omitempty"`
	Args       map[string]InputOrigin `json:"args,omitempty"`
}

// ReplacedBy 把新来源追加到覆盖链末尾，被替换的值不进入快照。
func (o InputOrigin) ReplacedBy(source InputSource) InputOrigin {
	chain := o.Chain
	if len(chain) == 0 && o.Source != "" {
		chain = []InputSource{o.Source}
	}
	// 一次分配出最终长度，既避免逐层扩容，也不与原来源共享底层数组。
	next := make([]InputSource, 0, len(chain)+1)
	next = append(next, chain...)
	return InputOrigin{Source: source, Overridden: o.Source != "", Chain: append(next, source)}
}
