package hello_agent

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// ==================== 抽象层 ====================

type LLMClient interface {
	Complete(ctx context.Context, prompt string, opts ...Option) (string, error)
}

type Tool interface {
	Name() string
	Description() string
	Execute(ctx context.Context, input string) (string, error)
}

type Option func(*completeOptions)
type completeOptions struct {
	temperature float32
	maxTokens   int
	stop        []string
}

// ==================== Agent 核心 ====================

type Agent struct {
	llm         LLMClient
	tools       map[string]Tool
	maxSteps    int
	stepTimeout time.Duration
	tracer      Tracer // 可观测钩子
}

type Step struct {
	Index       int
	Thought     string
	Action      string
	ActionInput string
	Observation string
	Error       error
	Latency     time.Duration
}

type RunResult struct {
	FinalAnswer string
	Steps       []Step
	TotalTokens int
}

func (a *Agent) Run(ctx context.Context, task string) (*RunResult, error) {
	result := &RunResult{Steps: make([]Step, 0, a.maxSteps)}
	scratchpad := ""

	// 关键防御：检测重复 action 防死循环
	actionHistory := make(map[string]int)

	for i := 0; i < a.maxSteps; i++ {
		stepCtx, cancel := context.WithTimeout(ctx, a.stepTimeout)
		stepStart := time.Now()
		step := Step{Index: i}

		// 1. 构建 prompt
		prompt := a.buildPrompt(task, scratchpad)

		// 2. 调用 LLM（关键：stop token 让模型停在 Observation 之前）
		resp, err := a.llm.Complete(stepCtx, prompt) // WithTemperature(0), // ReAct 用低温度
		// WithStop("Observation:"),

		cancel()

		if err != nil {
			step.Error = err
			step.Latency = time.Since(stepStart)
			result.Steps = append(result.Steps, step)
			return result, fmt.Errorf("step %d llm err: %w", i, err)
		}

		// 3. 解析输出
		parsed := parseReActOutput(resp)
		step.Thought = parsed.Thought
		step.Action = parsed.Action
		step.ActionInput = parsed.ActionInput

		// 4. 终止判断
		if parsed.FinalAnswer != "" {
			result.FinalAnswer = parsed.FinalAnswer
			step.Latency = time.Since(stepStart)
			result.Steps = append(result.Steps, step)
			return result, nil
		}

		// 5. 防死循环：同一 action+input 连续出现 3 次就报错
		key := parsed.Action + "::" + parsed.ActionInput
		actionHistory[key]++
		if actionHistory[key] >= 3 {
			return result, fmt.Errorf("agent stuck in loop: %s", key)
		}

		// 6. 执行工具
		tool, ok := a.tools[parsed.Action]
		if !ok {
			step.Observation = fmt.Sprintf("Error: tool '%s' not found. Available tools: %s",
				parsed.Action, a.toolNames())
		} else {
			obs, err := tool.Execute(stepCtx, parsed.ActionInput)
			if err != nil {
				step.Observation = fmt.Sprintf("Error: %v", err)
				step.Error = err
			} else {
				step.Observation = obs
			}
		}

		// 7. 累积到 scratchpad
		scratchpad += fmt.Sprintf("\nThought: %s\nAction: %s\nAction Input: %s\nObservation: %s\n",
			step.Thought, step.Action, step.ActionInput, step.Observation)

		step.Latency = time.Since(stepStart)
		result.Steps = append(result.Steps, step)

		// 8. 可观测打点
		if a.tracer != nil {
			a.tracer.OnStep(step)
		}
	}

	return result, errors.New("max steps exceeded")
}

// ==================== Prompt 构建 ====================

const reactPromptTemplate = `你是一个能使用工具解决问题的智能助手。

可用工具：
%s

严格按照以下格式回答：

Thought: 你对当前情况的思考
Action: 工具名（必须是上述工具之一）
Action Input: 工具输入
Observation: 工具返回结果（系统填充）
... (Thought/Action/Action Input/Observation 可重复)
Thought: 我已经知道答案了
Final Answer: 最终答案

任务：%s

%s`

func (a *Agent) buildPrompt(task, scratchpad string) string {
	var toolDesc strings.Builder
	for _, t := range a.tools {
		toolDesc.WriteString(fmt.Sprintf("- %s: %s\n", t.Name(), t.Description()))
	}
	return fmt.Sprintf(reactPromptTemplate, toolDesc.String(), task, scratchpad)
}

// ==================== 解析器（生产代码常坑点）====================

type ParsedOutput struct {
	Thought     string
	Action      string
	ActionInput string
	FinalAnswer string
}

var (
	thoughtRe     = regexp.MustCompile(`(?s)Thought:\s*(.+?)(?:\n(?:Action|Final Answer):|$)`)
	actionRe      = regexp.MustCompile(`Action:\s*(.+?)\n`)
	actionInputRe = regexp.MustCompile(`(?s)Action Input:\s*(.+?)(?:\nObservation:|\n*$)`)
	finalRe       = regexp.MustCompile(`(?s)Final Answer:\s*(.+)$`)
)

func parseReActOutput(s string) ParsedOutput {
	out := ParsedOutput{}
	if m := finalRe.FindStringSubmatch(s); m != nil {
		out.FinalAnswer = strings.TrimSpace(m[1])
		return out
	}
	if m := thoughtRe.FindStringSubmatch(s); m != nil {
		out.Thought = strings.TrimSpace(m[1])
	}
	if m := actionRe.FindStringSubmatch(s); m != nil {
		out.Action = strings.TrimSpace(m[1])
	}
	if m := actionInputRe.FindStringSubmatch(s); m != nil {
		out.ActionInput = strings.TrimSpace(m[1])
	}
	return out
}

func (a *Agent) toolNames() string {
	names := make([]string, 0, len(a.tools))
	for n := range a.tools {
		names = append(names, n)
	}
	return strings.Join(names, ", ")
}

// ==================== 可观测 ====================

type Tracer interface {
	OnStep(step Step)
}
