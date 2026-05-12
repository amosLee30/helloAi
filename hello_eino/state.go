// Package agent 实现一个完整的客服 Agent，对标 LangGraph Demo
//
// 覆盖 Eino 核心能力：
//  1. Graph State 管理 + Reducer
//  2. Lambda 节点（业务逻辑）
//  3. Branch 条件路由
//  4. Checkpoint 断点持久化
//  5. Interrupt 人工审批
//  6. Time-travel 历史回滚
//  7. Callback 可观测
package hello_eino

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"strings"

	"github.com/cloudwego/eino/schema"
)

// Eino Checkpoint 基于 gob 做序列化，需要把作为 Graph local state 的
// 自定义类型在全局注册表里登记。否则 marshal 时找不到类型名，
// 会报 "unknown type: hello_eino.AgentState"
func init() {
	schema.Register[AgentState]()
	schema.Register[Message]()
}

// ============================================================
// Part 1: State 定义
//
// 对应 LangGraph 里的 TypedDict AgentState
// Eino 用普通 Go struct，配合 GenLocalState 工厂创建
// ============================================================

// AgentState 是 Graph 执行期间的共享状态
// 每个 Node 都能读写它（通过 ctx），框架保证并发安全
type AgentState struct {
	// 对话历史：每个 Node 追加自己的消息
	// 对应 LangGraph 的 Annotated[list, operator.add]
	Messages []Message

	// 当前意图（路由用）
	Intent string

	// 工具调用信息
	ToolName   string
	ToolArgs   map[string]any
	ToolResult string

	// 人工审批状态："", "pending", "approved", "rejected"
	ApprovalStatus string

	// 执行步数（防死循环）
	StepCount int

	// 最终答案
	FinalAnswer string
}

// Message 模拟 LangChain 的 Message 类型
type Message struct {
	Role    string // human / ai / tool / system
	Content string
}

// AppendMessage 是 State 的"reducer"——把新消息追加到 Messages
// 这是 Eino 和 LangGraph 的设计差异：
//
//	LangGraph：用 Annotated 注解告诉框架"这个字段用 operator.add 合并"
//	Eino：用户自己在 Node 里写 state.Messages = append(...)，更显式
func (s *AgentState) AppendMessage(role, content string) {
	s.Messages = append(s.Messages, Message{Role: role, Content: content})
}

// ============================================================
// Part 2: 工具定义
// ============================================================

// 模拟订单数据
var mockOrders = map[string]map[string]string{
	"ORD001": {"status": "已发货", "product": "iPhone 15", "estimated": "明天送达"},
	"ORD002": {"status": "处理中", "product": "AirPods Pro", "estimated": "3天内发货"},
	"ORD003": {"status": "已完成", "product": "MacBook Air", "estimated": "已签收"},
}

// QueryOrder 查询订单
func QueryOrder(orderID string) string {
	order, ok := mockOrders[orderID]
	if !ok {
		return fmt.Sprintf("订单 %s 不存在", orderID)
	}
	b, _ := json.Marshal(order)
	return string(b)
}

// ProcessRefund 处理退款（危险操作，需要审批）
func ProcessRefund(orderID, reason string) string {
	amount := rand.Intn(4900) + 100
	return fmt.Sprintf("退款已处理：订单 %s，原因：%s，金额：¥%d", orderID, reason, amount)
}

// QueryFAQ 查询常见问题
func QueryFAQ(question string) string {
	faqs := map[string]string{
		"退货": "支持 7 天无理由退货，订单页申请。",
		"发票": "订单完成后 7 天内在订单详情页申请发票。",
		"配送": "默认顺丰，1-3 个工作日送达。",
	}
	for k, v := range faqs {
		if strings.Contains(question, k) {
			return v
		}
	}
	return "暂无相关 FAQ，已转人工"
}

// ToolName -> 函数 映射，方便统一调度
var Tools = map[string]func(args map[string]any) string{
	"query_order": func(args map[string]any) string {
		return QueryOrder(args["order_id"].(string))
	},
	"process_refund": func(args map[string]any) string {
		return ProcessRefund(args["order_id"].(string), args["reason"].(string))
	},
	"query_faq": func(args map[string]any) string {
		return QueryFAQ(args["question"].(string))
	},
}

// 需要人工审批的危险工具
var DangerousTools = map[string]bool{
	"process_refund": true,
}

// ============================================================
// Part 3: 模拟 LLM（不依赖外部 API）
// ============================================================

// MockLLM 模拟 LLM 的意图识别能力
// 真实场景换成 openai.ChatModel 等
type MockLLM struct{}

// IntentResult 是 LLM 返回的结构化决策
type IntentResult struct {
	Intent    string
	ToolName  string
	ToolArgs  map[string]any
	AIThought string
}

// RecognizeIntent 根据用户输入识别意图
func (m *MockLLM) RecognizeIntent(ctx context.Context, userInput string) *IntentResult {
	// 提取订单号
	orderID := "ORD001"
	for _, w := range strings.Fields(userInput) {
		if strings.HasPrefix(w, "ORD") {
			orderID = w
			break
		}
	}

	switch {
	case strings.Contains(userInput, "退款"):
		return &IntentResult{
			Intent:    "refund",
			ToolName:  "process_refund",
			ToolArgs:  map[string]any{"order_id": orderID, "reason": "用户申请退款"},
			AIThought: fmt.Sprintf("用户要求退款订单 %s，需要人工审批", orderID),
		}
	case strings.Contains(userInput, "订单") || strings.Contains(userInput, "快递"):
		return &IntentResult{
			Intent:    "query_order",
			ToolName:  "query_order",
			ToolArgs:  map[string]any{"order_id": orderID},
			AIThought: "用户查询订单状态",
		}
	case strings.Contains(userInput, "退货") || strings.Contains(userInput, "发票") || strings.Contains(userInput, "配送"):
		return &IntentResult{
			Intent:    "faq",
			ToolName:  "query_faq",
			ToolArgs:  map[string]any{"question": userInput},
			AIThought: "用户咨询 FAQ",
		}
	default:
		return &IntentResult{
			Intent:    "chitchat",
			ToolName:  "",
			AIThought: "闲聊，无需调用工具",
		}
	}
}

// GenerateResponse 模拟最终回复生成
func (m *MockLLM) GenerateResponse(ctx context.Context, state *AgentState) string {
	if state.ToolResult != "" {
		return fmt.Sprintf("根据查询结果：%s。还有什么可以帮您？", state.ToolResult)
	}
	return "您好！请问还有其他问题吗？"
}
