// checkpoint_store.go - 实现内存版 CheckPointStore
//
// Eino 没有内置 CheckPointStore 实现，需要用户自己实现这个接口
// 这正是 Eino 的设计哲学：核心库不绑定存储方案
//
// 生产环境推荐：
//   - Redis（分布式、高性能）
//   - MySQL/Postgres（持久、事务）
//   - 对象存储（大状态）

package hello_eino

import (
	"context"
	"errors"
	"sync"
)

// InMemoryCheckPointStore 是一个简单的内存 KV 存储
// 实现 compose.CheckPointStore 接口
type InMemoryCheckPointStore struct {
	mu   sync.RWMutex
	data map[string][]byte
}

// NewInMemoryCheckPointStore 创建一个新的内存 Checkpoint 存储
func NewInMemoryCheckPointStore() *InMemoryCheckPointStore {
	return &InMemoryCheckPointStore{
		data: make(map[string][]byte),
	}
}

// Get 读取 Checkpoint
// key 是 Eino 框架生成的，包含 CheckPointID + 内部信息
func (s *InMemoryCheckPointStore) Get(ctx context.Context, key string) ([]byte, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	v, ok := s.data[key]
	return v, ok, nil
}

// Set 写入 Checkpoint
func (s *InMemoryCheckPointStore) Set(ctx context.Context, key string, value []byte) error {
	if key == "" {
		return errors.New("empty key")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data[key] = value
	return nil
}

// Keys 列出所有 key（用于调试和 Time-travel）
func (s *InMemoryCheckPointStore) Keys() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	keys := make([]string, 0, len(s.data))
	for k := range s.data {
		keys = append(keys, k)
	}
	return keys
}

// Size 返回存储大小（调试用）
func (s *InMemoryCheckPointStore) Size() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.data)
}
