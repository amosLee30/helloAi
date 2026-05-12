// graph.go - 构建 Eino StateGraph 并注册所有节点
//
// 这里展示 Eino 的 5 个核心编排能力：
//   1. AddLambdaNode：注册函数节点
//   2. AddBranch：条件路由（对应 LangGraph 的 conditional_edges）
//   3. WithGenLocalState：生成共享 State
//   4. WithInterruptBeforeNodes：设置中断点
//   5. WithCheckPointStore：启用 Checkpoint

package hello_eino

import (
	"context"
	"errors"
	"fmt"

	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
)

// 节点间传递的载体在 Checkpoint 里也要注册，否则恢复执行时无法反序列化
func init() {
	schema.Register[NodeInput]()
	schema.Register[NodeOutput]()
}

const MaxSteps = 10

var llm = &MockLLM{}

// ============================================================
// Part 1: Lambda 节点定义
//
// Lambda 节点是 Eino 里最灵活的节点类型：
// 它就是一个普通的 Go 函数，输入输出类型由你定
//
// Eino 用 GetState/SetState 让节点访问共享 State
// 对应 LangGraph 里 Node 函数的 (state) -> {...} 模式
// ============================================================

// NodeInput 是节点间传递的载体（这里简单用 string，可以是任意类型）
type NodeInput struct {
	UserInput string // 第一个节点用
}

// NodeOutput 是节点输出
type NodeOutput struct {
	Done bool // 是否到达终止节点
}

// nodeIntentRecognition 意图识别节点
// 对应 LangGraph 的 node_intent_recognition
func nodeIntentRecognition(ctx context.Context, in NodeInput) (NodeInput, error) {
	fmt.Printf("\n[Node] 意图识别  | input=%s\n", in.UserInput)

	// Eino 用 ProcessState 提供"读写 State"的能力，框架保证并发安全
	err := compose.ProcessState[*AgentState](ctx, func(_ context.Context, state *AgentState) error {
		// 把用户消息追加到 State
		state.AppendMessage("human", in.UserInput)

		// 调 LLM
		decision := llm.RecognizeIntent(ctx, in.UserInput)
		state.AppendMessage("ai", "[思考] "+decision.AIThought)

		// 把决策写回 State
		state.Intent = decision.Intent
		state.ToolName = decision.ToolName
		state.ToolArgs = decision.ToolArgs
		state.StepCount++

		fmt.Printf("  intent=%s, tool=%s\n", decision.Intent, decision.ToolName)
		return nil
	})

	return in, err
}

// nodeToolExecution 工具执行节点
func nodeToolExecution(ctx context.Context, in NodeInput) (NodeInput, error) {
	fmt.Println("\n[Node] 工具执行")

	err := compose.ProcessState[*AgentState](ctx, func(_ context.Context, state *AgentState) error {
		toolFn, ok := Tools[state.ToolName]
		if !ok {
			return fmt.Errorf("tool not found: %s", state.ToolName)
		}

		result := toolFn(state.ToolArgs)
		state.AppendMessage("tool", result)
		state.ToolResult = result
		state.StepCount++

		fmt.Printf("  result=%s\n", result)
		return nil
	})

	return in, err
}

// nodeHumanApprovalRequest 请求人工审批节点
// 这个节点本身只是"记录请求"，真正的暂停由 WithInterruptBeforeNodes 触发
func nodeHumanApprovalRequest(ctx context.Context, in NodeInput) (NodeInput, error) {
	fmt.Println("\n[Node] 请求人工审批  ⚠️")

	err := compose.ProcessState[*AgentState](ctx, func(_ context.Context, state *AgentState) error {
		state.AppendMessage("system",
			fmt.Sprintf("⚠️ 高风险操作待审批：%s, 参数: %v", state.ToolName, state.ToolArgs))
		// 注意：不要在这里把 ApprovalStatus 重置为 "pending"。
		// 中断在本节点 *之前* 触发，恢复时框架先调用 StateModifier 设置
		// approved/rejected，再执行本节点。如果这里覆盖回 pending，
		// 后面 branchAfterApproval 就永远走不到 approved_execution。
		return nil
	})

	return in, err
}

// nodeApprovedExecution 审批通过后真正执行
func nodeApprovedExecution(ctx context.Context, in NodeInput) (NodeInput, error) {
	fmt.Println("\n[Node] 审批通过，执行操作")

	err := compose.ProcessState[*AgentState](ctx, func(_ context.Context, state *AgentState) error {
		toolFn := Tools[state.ToolName]
		result := toolFn(state.ToolArgs)
		state.AppendMessage("tool", result)
		state.ToolResult = result
		fmt.Printf("  result=%s\n", result)
		return nil
	})

	return in, err
}

// nodeRejected 审批拒绝
func nodeRejected(ctx context.Context, in NodeInput) (NodeOutput, error) {
	fmt.Println("\n[Node] 审批拒绝")

	err := compose.ProcessState[*AgentState](ctx, func(_ context.Context, state *AgentState) error {
		msg := "您的申请需要进一步核实，已转人工客服。"
		state.AppendMessage("ai", msg)
		state.FinalAnswer = msg
		return nil
	})

	return NodeOutput{Done: true}, err
}

// nodeGenerateResponse 生成最终回复
func nodeGenerateResponse(ctx context.Context, in NodeInput) (NodeOutput, error) {
	fmt.Println("\n[Node] 生成回复")

	err := compose.ProcessState[*AgentState](ctx, func(_ context.Context, state *AgentState) error {
		response := llm.GenerateResponse(ctx, state)
		state.AppendMessage("ai", response)
		state.FinalAnswer = response
		fmt.Printf("  回复: %s\n", response)
		return nil
	})

	return NodeOutput{Done: true}, err
}

// ============================================================
// Part 2: Branch 路由函数
//
// 对应 LangGraph 的 conditional_edges
// Eino 的 Branch 接受一个函数，返回下一个节点名
// ============================================================

// branchAfterIntent 意图识别后的路由
func branchAfterIntent(ctx context.Context, _ NodeInput) (string, error) {
	var nextNode string
	err := compose.ProcessState[*AgentState](ctx, func(_ context.Context, state *AgentState) error {
		// 防死循环
		if state.StepCount >= MaxSteps {
			nextNode = "generate_response"
			return nil
		}

		// 没有工具：直接回复
		if state.ToolName == "" {
			nextNode = "generate_response"
			return nil
		}

		// 危险工具：请求审批
		if DangerousTools[state.ToolName] {
			nextNode = "human_approval_request"
			return nil
		}

		// 普通工具：直接执行
		nextNode = "tool_execution"
		return nil
	})

	return nextNode, err
}

// branchAfterApproval 审批后的路由
func branchAfterApproval(ctx context.Context, _ NodeInput) (string, error) {
	var nextNode string
	err := compose.ProcessState[*AgentState](ctx, func(_ context.Context, state *AgentState) error {
		if state.ApprovalStatus == "approved" {
			nextNode = "approved_execution"
		} else {
			nextNode = "rejected"
		}
		return nil
	})
	return nextNode, err
}

// ============================================================
// Part 3: 构建 Graph
// ============================================================

// BuildCustomerServiceGraph 构建客服 Agent 状态图
//
// 关键 API：
//   - NewGraph：创建 Graph
//   - WithGenLocalState：声明 State 工厂函数
//   - AddLambdaNode：添加函数节点
//   - AddBranch：添加条件分支
//   - AddEdge：添加普通边
//   - Compile 时传 WithCheckPointStore 启用断点
//   - Compile 时传 WithInterruptBeforeNodes 设置中断点
func BuildCustomerServiceGraph(
	ctx context.Context,
	checkPointStore compose.CheckPointStore, // 传 nil 表示不启用 Checkpoint
) (compose.Runnable[NodeInput, NodeOutput], error) {

	// 1. 创建 Graph，声明 State 工厂
	// WithGenLocalState 对应 LangGraph 的 StateGraph(AgentState)
	g := compose.NewGraph[NodeInput, NodeOutput](
		compose.WithGenLocalState(func(_ context.Context) *AgentState {
			return &AgentState{
				Messages:  make([]Message, 0),
				ToolArgs:  make(map[string]any),
				StepCount: 0,
			}
		}),
	)

	// 2. 注册所有节点
	if err := g.AddLambdaNode("intent_recognition",
		compose.InvokableLambda(nodeIntentRecognition)); err != nil {
		return nil, err
	}
	if err := g.AddLambdaNode("tool_execution",
		compose.InvokableLambda(nodeToolExecution)); err != nil {
		return nil, err
	}
	if err := g.AddLambdaNode("human_approval_request",
		compose.InvokableLambda(nodeHumanApprovalRequest)); err != nil {
		return nil, err
	}
	if err := g.AddLambdaNode("approved_execution",
		compose.InvokableLambda(nodeApprovedExecution)); err != nil {
		return nil, err
	}
	if err := g.AddLambdaNode("rejected",
		compose.InvokableLambda(nodeRejected)); err != nil {
		return nil, err
	}
	if err := g.AddLambdaNode("generate_response",
		compose.InvokableLambda(nodeGenerateResponse)); err != nil {
		return nil, err
	}

	// 3. 添加 Branch（条件路由）
	if err := g.AddBranch("intent_recognition", compose.NewGraphBranch(
		branchAfterIntent,
		map[string]bool{
			"tool_execution":         true,
			"human_approval_request": true,
			"generate_response":      true,
		},
	)); err != nil {
		return nil, err
	}

	if err := g.AddBranch("human_approval_request", compose.NewGraphBranch(
		branchAfterApproval,
		map[string]bool{
			"approved_execution": true,
			"rejected":           true,
		},
	)); err != nil {
		return nil, err
	}

	// 4. 添加普通边
	if err := g.AddEdge("tool_execution", "generate_response"); err != nil {
		return nil, err
	}
	if err := g.AddEdge("approved_execution", "generate_response"); err != nil {
		return nil, err
	}

	// 5. 起点和终点
	if err := g.AddEdge(compose.START, "intent_recognition"); err != nil {
		return nil, err
	}
	if err := g.AddEdge("generate_response", compose.END); err != nil {
		return nil, err
	}
	if err := g.AddEdge("rejected", compose.END); err != nil {
		return nil, err
	}

	// 6. 编译
	compileOpts := []compose.GraphCompileOption{}

	if checkPointStore != nil {
		// 启用 Checkpoint + 在审批节点前中断
		// 这两个组合 = Human-in-the-loop
		compileOpts = append(compileOpts,
			compose.WithCheckPointStore(checkPointStore),
			compose.WithInterruptBeforeNodes([]string{"human_approval_request"}),
		)
	}

	return g.Compile(ctx, compileOpts...)
}

// ============================================================
// Part 4: 辅助函数 - 从 Runnable 获取最终 State
// ============================================================

// GetFinalState 从 Runnable 执行的 ctx 里取出最终 State
// Eino 把 State 存在 ctx 里，通过 ProcessState 访问
func GetFinalState(ctx context.Context) (*AgentState, error) {
	var result *AgentState
	err := compose.ProcessState[*AgentState](ctx, func(_ context.Context, state *AgentState) error {
		result = state
		return nil
	})
	if result == nil {
		return nil, errors.New("state not found in ctx")
	}
	return result, err
}

// 占位，让编译通过
var _ = schema.Message{}
