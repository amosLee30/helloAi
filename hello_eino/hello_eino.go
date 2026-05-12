// main.go - 主程序，演示所有场景
//
// 场景对照（和 LangGraph Demo 完全一致）：
//   场景1: 普通工具调用（查询订单）
//   场景2: 无工具（闲聊）
//   场景3: Human-in-the-loop（退款审批通过）
//   场景4: Human-in-the-loop（退款审批拒绝）
//   场景5: Checkpoint 断点恢复
//   场景6: 可观测（Callback 打点）

package hello_eino

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/cloudwego/eino/callbacks"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
)

// ============================================================
// 辅助函数
// ============================================================

func divider(title string) {
	fmt.Println("\n" + "============================================================")
	fmt.Println("🎬 " + title)
	fmt.Println("============================================================")
}

func printState(state *AgentState, title string) {
	fmt.Printf("\n──── %s ────\n", title)
	fmt.Printf("  StepCount:      %d\n", state.StepCount)
	fmt.Printf("  Intent:         %s\n", state.Intent)
	fmt.Printf("  ToolName:       %s\n", state.ToolName)
	fmt.Printf("  ApprovalStatus: %s\n", state.ApprovalStatus)
	fmt.Printf("  FinalAnswer:    %s\n", state.FinalAnswer)
	fmt.Printf("  Messages (%d):\n", len(state.Messages))
	for _, m := range state.Messages {
		content := m.Content
		if len(content) > 60 {
			content = content[:60] + "..."
		}
		fmt.Printf("    [%s] %s\n", m.Role, content)
	}
}

// ============================================================
// 场景 1: 普通工具调用
// ============================================================

func demoNormalToolCall(ctx context.Context) {
	divider("场景1: 普通工具调用（查询订单 ORD001）")

	runnable, err := BuildCustomerServiceGraph(ctx, nil)
	if err != nil {
		log.Fatal(err)
	}

	_, err = runnable.Invoke(ctx, NodeInput{
		UserInput: "我的订单 ORD001 现在什么状态？",
	})
	if err != nil {
		log.Fatal(err)
	}

	fmt.Println("\n✅ 场景1 完成")
}

// ============================================================
// 场景 2: 无工具调用
// ============================================================

func demoNoTool(ctx context.Context) {
	divider("场景2: 无工具调用（闲聊）")

	runnable, _ := BuildCustomerServiceGraph(ctx, nil)
	_, err := runnable.Invoke(ctx, NodeInput{
		UserInput: "你好，请问你能做什么？",
	})
	if err != nil {
		log.Fatal(err)
	}

	fmt.Println("\n✅ 场景2 完成")
}

// ============================================================
// 场景 3: Human-in-the-loop（审批通过）
//
// 三步走（和 LangGraph Demo 一致）：
//   Step A: 第一次 Invoke，在 human_approval_request 前自动中断
//   Step B: 外部修改 State（设置 approval_status = approved）
//   Step C: 第二次 Invoke 从断点继续
// ============================================================

func demoHumanInLoopApproved(ctx context.Context) {
	divider("场景3: Human-in-the-loop（退款审批通过）")

	store := NewInMemoryCheckPointStore()
	runnable, err := BuildCustomerServiceGraph(ctx, store)
	if err != nil {
		log.Fatal(err)
	}

	// 同一会话用同一个 CheckPointID（类似 LangGraph 的 thread_id）
	checkPointID := "session_refund_approved"

	// ── Step A: 第一次执行 ──
	fmt.Println("\n--- Step A: 第一次执行（预期在审批节点前中断）---")
	_, err = runnable.Invoke(ctx,
		NodeInput{UserInput: "我要退款，订单号 ORD001"},
		compose.WithCheckPointID(checkPointID),
	)

	// 检查中断
	if info, ok := compose.ExtractInterruptInfo(err); ok {
		fmt.Printf("\n📌 检测到中断:\n")
		fmt.Printf("  中断节点: %v\n", info.RerunNodes)
		fmt.Printf("  Checkpoint 数量: %d\n", store.Size())
	} else if err != nil {
		log.Fatal(err)
	}

	// ── Step B: 外部审批 ──
	fmt.Println("\n--- Step B: 人工审批（通过）---")
	fmt.Println("  审批员：通过退款申请")

	// ── Step C: 从中断点继续，并通过 StateModifier 修改 State ──
	fmt.Println("\n--- Step C: 从断点恢复执行 ---")
	_, err = runnable.Invoke(ctx,
		NodeInput{}, // 输入忽略，从 Checkpoint 恢复
		compose.WithCheckPointID(checkPointID),
		compose.WithStateModifier(func(_ context.Context, _ compose.NodePath, state any) error {
			// 这个回调在恢复执行前被调用，让你修改 State
			s := state.(*AgentState)
			s.ApprovalStatus = "approved"
			fmt.Println("  ✏️ StateModifier 已设置 approval_status=approved")
			return nil
		}),
	)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Println("\n✅ 场景3 完成")
}

// ============================================================
// 场景 4: Human-in-the-loop（审批拒绝）
// ============================================================

func demoHumanInLoopRejected(ctx context.Context) {
	divider("场景4: Human-in-the-loop（退款审批拒绝）")

	store := NewInMemoryCheckPointStore()
	runnable, _ := BuildCustomerServiceGraph(ctx, store)
	checkPointID := "session_refund_rejected"

	// 第一次执行（中断）
	fmt.Println("\n--- Step A: 第一次执行 ---")
	_, err := runnable.Invoke(ctx,
		NodeInput{UserInput: "帮我退款 ORD002"},
		compose.WithCheckPointID(checkPointID),
	)
	if _, ok := compose.ExtractInterruptInfo(err); ok {
		fmt.Println("📌 已在审批节点前中断")
	}

	// 审批拒绝
	fmt.Println("\n--- Step B: 人工审批（拒绝）---")

	// 恢复执行（状态设为 rejected）
	fmt.Println("\n--- Step C: 恢复执行 ---")
	_, err = runnable.Invoke(ctx,
		NodeInput{},
		compose.WithCheckPointID(checkPointID),
		compose.WithStateModifier(func(_ context.Context, _ compose.NodePath, state any) error {
			state.(*AgentState).ApprovalStatus = "rejected"
			return nil
		}),
	)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Println("\n✅ 场景4 完成")
}

// ============================================================
// 场景 5: Checkpoint 断点恢复（模拟程序崩溃）
// ============================================================

func demoCheckpointRecovery(ctx context.Context) {
	divider("场景5: Checkpoint 断点恢复")

	store := NewInMemoryCheckPointStore()

	// 模拟"第一次运行"——走退款流程，会在 human_approval_request 前中断并写 checkpoint
	// 注意：纯查询流程没有中断点，跑完就结束、不会留下 checkpoint，
	// 所以这里必须用退款入口才能演示"程序崩溃→恢复"
	fmt.Println("\n--- 第一次运行（模拟跑到一半，进程崩溃）---")
	runnable1, _ := BuildCustomerServiceGraph(ctx, store)
	_, err := runnable1.Invoke(ctx,
		NodeInput{UserInput: "申请退款 ORD003"},
		compose.WithCheckPointID("recovery_demo"),
	)
	if info, ok := compose.ExtractInterruptInfo(err); ok {
		fmt.Printf("📌 已在中断节点前停下: %v\n", info.RerunNodes)
	} else if err != nil {
		log.Printf("第一次运行: %v", err)
	}

	fmt.Printf("\nCheckpoint 数量: %d\n", store.Size())
	fmt.Printf("Checkpoint keys: %v\n", store.Keys())

	// 模拟"程序重启"——重新创建 runnable，但用同样的 store
	fmt.Println("\n--- 模拟程序重启，用同样的 CheckPointID 恢复 ---")
	runnable2, _ := BuildCustomerServiceGraph(ctx, store)
	_, err = runnable2.Invoke(ctx,
		NodeInput{},
		compose.WithCheckPointID("recovery_demo"),
		// 恢复时注入审批结果，让流程能继续跑到终点
		compose.WithStateModifier(func(_ context.Context, _ compose.NodePath, state any) error {
			state.(*AgentState).ApprovalStatus = "approved"
			fmt.Println("  ✏️ 恢复后 StateModifier 注入 approval_status=approved")
			return nil
		}),
	)
	if err != nil {
		log.Printf("恢复执行: %v", err)
	}

	fmt.Println("\n✅ 场景5 完成（生产中用 Redis 实现跨进程恢复）")
}

// ============================================================
// 场景 6: Callback 可观测
//
// Eino 的 Callback 机制是横切的——所有节点执行前后自动触发
// 不需要在业务代码里手动埋点
// ============================================================

type TracingHandler struct {
	startTimes map[string]time.Time
}

func NewTracingHandler() *TracingHandler {
	return &TracingHandler{
		startTimes: make(map[string]time.Time),
	}
}

func (h *TracingHandler) OnStart(ctx context.Context, info *callbacks.RunInfo, in callbacks.CallbackInput) context.Context {
	h.startTimes[info.Name] = time.Now()
	fmt.Printf("  📍 [Trace] %s 开始\n", info.Name)
	return ctx
}

func (h *TracingHandler) OnEnd(ctx context.Context, info *callbacks.RunInfo, out callbacks.CallbackOutput) context.Context {
	if start, ok := h.startTimes[info.Name]; ok {
		fmt.Printf("  📍 [Trace] %s 结束，耗时 %v\n", info.Name, time.Since(start))
	}
	return ctx
}

func (h *TracingHandler) OnError(ctx context.Context, info *callbacks.RunInfo, err error) context.Context {
	fmt.Printf("  📍 [Trace] %s 出错: %v\n", info.Name, err)
	return ctx
}

func (h *TracingHandler) OnStartWithStreamInput(ctx context.Context, info *callbacks.RunInfo, in *schema.StreamReader[callbacks.CallbackInput]) context.Context {
	in.Close()
	return ctx
}

func (h *TracingHandler) OnEndWithStreamOutput(ctx context.Context, info *callbacks.RunInfo, out *schema.StreamReader[callbacks.CallbackOutput]) context.Context {
	out.Close()
	return ctx
}

func demoCallback(ctx context.Context) {
	divider("场景6: Callback 可观测（OTel 风格的链路追踪）")

	// 注册全局 Handler——一行代码完成全链路打点
	handler := NewTracingHandler()
	callbacks.AppendGlobalHandlers(handler)

	runnable, _ := BuildCustomerServiceGraph(ctx, nil)
	_, err := runnable.Invoke(ctx, NodeInput{
		UserInput: "查询订单 ORD001",
	})
	if err != nil {
		log.Fatal(err)
	}

	fmt.Println("\n✅ 场景6 完成（生产中接 OpenTelemetry / Langfuse / APMPlus）")
}

// ============================================================
// 主入口
// ============================================================

func HelloEino() {
	ctx := context.Background()

	demoNormalToolCall(ctx)
	demoNoTool(ctx)
	demoHumanInLoopApproved(ctx)
	demoHumanInLoopRejected(ctx)
	demoCheckpointRecovery(ctx)
	demoCallback(ctx)

	fmt.Println("\n" + "============================================================")
	fmt.Println("🎉 所有 Eino 场景演示完成")
	fmt.Println("============================================================")
	fmt.Println(`
复习要点：
  ✅ Graph + State：用 WithGenLocalState 声明，节点用 ProcessState 读写
  ✅ Node：Lambda 节点是函数 (ctx, input) -> (output, error)
  ✅ Branch：用 NewGraphBranch 做条件路由
  ✅ Checkpoint：实现 CheckPointStore 接口，传给 WithCheckPointStore
  ✅ Human-in-loop：WithInterruptBeforeNodes + WithStateModifier 三步走
  ✅ Callback：实现 5 个方法的 Handler，AppendGlobalHandlers 注册

对比 LangGraph：
  - State 管理：LangGraph 用 Reducer 注解；Eino 用 ProcessState 显式读写
  - Conditional Edge：LangGraph 返回字符串；Eino 同样返回字符串
  - Checkpoint：LangGraph 内置 SqliteSaver；Eino 需要自己实现存储
  - 流式：LangGraph 基础支持；Eino 四种调用模式自动转换（一等公民）
  - 类型安全：LangGraph 弱（Python）；Eino 强（编译期检查）
`)
}
