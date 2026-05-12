# Eino 客服 Agent 完整 Demo

完整对标 Day 2 的 LangGraph Demo，覆盖 Eino 所有核心能力。

## 文件结构

```
eino_demo/
├── state.go              # State 定义 + 工具 + Mock LLM
├── checkpoint_store.go   # InMemory CheckPointStore 实现
├── graph.go              # Node + Branch + Graph 构建
├── main.go               # 6 个场景演示
├── go.mod
└── README.md
```

## 运行

```bash
cd eino_demo
go mod tidy        # 拉依赖
go run .
```

## 6 个场景

| 场景 | 覆盖能力 |
|------|----------|
| 1. 查询订单 | Graph + State + Lambda Node + Branch |
| 2. 闲聊 | 无工具路由分支 |
| 3. 退款审批通过 | Checkpoint + InterruptBeforeNodes + StateModifier |
| 4. 退款审批拒绝 | 同上 + 拒绝分支 |
| 5. 断点恢复 | CheckPointStore 跨进程恢复 |
| 6. Callback 追踪 | AppendGlobalHandlers 全链路打点 |

## 核心 API 速查

### 1. State 声明
```go
g := compose.NewGraph[NodeInput, NodeOutput](
    compose.WithGenLocalState(func(ctx context.Context) *AgentState {
        return &AgentState{...}
    }),
)
```

### 2. 在 Node 里读写 State
```go
compose.ProcessState[*AgentState](ctx, func(_ context.Context, state *AgentState) error {
    state.Messages = append(state.Messages, msg)  // 直接改
    return nil
})
```

### 3. Lambda 节点
```go
g.AddLambdaNode("my_node", compose.InvokableLambda(
    func(ctx context.Context, in MyInput) (MyOutput, error) {
        // ...
    },
))
```

### 4. 条件路由（Branch）
```go
g.AddBranch("from_node", compose.NewGraphBranch(
    routerFn,  // func(ctx, input) (string, error) 返回下一节点名
    map[string]bool{"node_a": true, "node_b": true},
))
```

### 5. Checkpoint + Human-in-the-loop
```go
runnable, _ := g.Compile(ctx,
    compose.WithCheckPointStore(myStore),
    compose.WithInterruptBeforeNodes([]string{"approval_node"}),
)

// 第一次执行（会在 approval_node 前中断）
_, err := runnable.Invoke(ctx, input,
    compose.WithCheckPointID("session_001"),
)

// 检查中断
if info, ok := compose.ExtractInterruptInfo(err); ok {
    // ...
}

// 恢复执行（可同时改 State）
runnable.Invoke(ctx, nil,
    compose.WithCheckPointID("session_001"),
    compose.WithStateModifier(func(_ context.Context, _ string, state any) error {
        state.(*AgentState).Approved = true
        return nil
    }),
)
```

### 6. Callback 全局打点
```go
type MyHandler struct{}
func (h *MyHandler) OnStart(...) context.Context { ... }
func (h *MyHandler) OnEnd(...) context.Context { ... }
// ... 实现 5 个方法

callbacks.AppendGlobalHandlers(&MyHandler{})
```

## 接真实 LLM

把 `state.go` 里的 `MockLLM` 换成真实的 ChatModel：

```go
import openaillm "github.com/cloudwego/eino-ext/components/model/openai"

llm, err := openaillm.NewChatModel(ctx, &openaillm.ChatModelConfig{
    APIKey:      os.Getenv("OPENAI_API_KEY"),
    Model:       "gpt-4o-mini",
    BaseURL:     "https://api.deepseek.com/v1",  // 可换成 DeepSeek/豆包等
    Temperature: ptr(float32(0)),
})

// 用 AddChatModelNode 替代 AddLambdaNode
g.AddChatModelNode("llm", llm)
```

## 生产建议

| 关注点 | 生产做法 |
|--------|----------|
| CheckPointStore | 实现 Redis 版本（参考 InMemory 接口） |
| 类型注册 | 自定义 struct 用 `compose.RegisterSerializableType` 注册 |
| 流式 | 在 Compile 时用 Stream 模式，TTFT 显著降低 |
| 可观测 | Callback 集成 OpenTelemetry / Langfuse / APMPlus |
| 错误处理 | 每个 Node 用 errgroup 风格处理，配合 Callback OnError |
