package conversions

// cache.go：§10.3 结果缓存。cacheable 边的结果落盘
// state/cache/conversions/<sha256(from|to|params|file)>，TTL 7 天 + LRU 上限，
// 命中返回 {cached:true}（响应组装在编排层）。
//
// key 组成（文档外扩展细节，已登记 PROBLEMS）：
//   sha256(from \x00 to \x00 params \x00 fileSha256Hex)
//   - from/to 为归一化格式（NormalizeFormat）；
//   - params 为调用参数原始字节（无则空）；
//   - file 语义 = 文件内容 sha256（用户拍板：路径 hash 会误命中）——
//     params 顶层 "file" 为 string 路径时读内容哈希参与；无 file 字段、
//     非 string、读取失败一律按无 file 处理（保守不误命中）。
//
// 容量（文档外扩展数字）：内存 LRU 256 条；磁盘条目超 1024 时按 ts
// 淘汰最老。TTL = 7 天（§10.3 默认）。

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// CacheTTL 结果缓存有效期（§10.3 TTL 默认 7 天）。
	CacheTTL = 7 * 24 * time.Hour
	// memLimit 内存 LRU 上限。
	memLimit = 256
	// diskLimit 磁盘条目上限（超出按 ts 淘汰最老）。
	diskLimit = 1024
)

// Cache 是转换结果缓存（§10.3）。并发安全。
type Cache struct {
	root    string
	memCap  int
	diskCap int

	mu    sync.Mutex
	mem   map[string][]byte // key → result（LRU 命中源）
	lru   []string          // front=最新（与 mem 同步维护）
	usage map[string]int64  // key → last ts（仅内存态）
}

// NewCache 创建缓存（root = state/cache/conversions；目录不存在时延迟创建）。
func NewCache(root string) *Cache {
	return &Cache{
		root:    root,
		memCap:  memLimit,
		diskCap: diskLimit,
		mem:     map[string][]byte{},
		usage:   map[string]int64{},
	}
}

// KeyOf 计算缓存键（十六进制小写）。file 非 nil 时以内容 sha256 参与
//（用户拍板：路径 hash 会误命中）。
func KeyOf(from, to string, params []byte, file []byte) string {
	h := sha256.New()
	h.Write([]byte(NormalizeFormat(from)))
	h.Write([]byte{0})
	h.Write([]byte(NormalizeFormat(to)))
	h.Write([]byte{0})
	h.Write(params)
	h.Write([]byte{0})
	if len(file) > 0 {
		fh := sha256.Sum256(file)
		h.Write([]byte(hex.EncodeToString(fh[:])))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// FileHash 计算文件内容 sha256（编排层提取 params.file 时用）。
func FileHash(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]), nil
}

// Get 命中返回 (result, true)。内存未命中时读盘；磁盘条目过期删除。
func (c *Cache) Get(key string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if v, ok := c.mem[key]; ok {
		c.touch(key)
		return v, true
	}
	ent, ok := c.readDiskLocked(key)
	if !ok {
		return nil, false
	}
	if time.Since(ent.Ts) > CacheTTL {
		_ = os.Remove(filepath.Join(c.root, key+".json"))
		return nil, false
	}
	c.mem[key] = ent.Result
	c.usage[key] = ent.Ts.UnixNano()
	c.lru = append(c.lru, key)
	c.evictMemLocked()
	return ent.Result, true
}

// Put 写入内存 LRU + 落盘（§10.3）。
func (c *Cache) Put(key, from, to string, result []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.mem[key] = result
	c.usage[key] = time.Now().UnixNano()
	c.lru = append(c.lru, key)
	c.evictMemLocked()
	if err := c.writeDiskLocked(key, from, to, result); err == nil {
		c.evictDiskLocked()
	}
}

// touch 把 key 移到 LRU 最前。
func (c *Cache) touch(key string) {
	for i, k := range c.lru {
		if k == key {
			c.lru = append(c.lru[:i], c.lru[i+1:]...)
			break
		}
	}
	c.lru = append(c.lru, key)
}

// evictMemLocked 内存 LRU 超限淘汰最老（仅淘汰内存，不删盘）。
func (c *Cache) evictMemLocked() {
	for len(c.lru) > c.memCap {
		old := c.lru[0]
		c.lru = c.lru[1:]
		delete(c.mem, old)
		delete(c.usage, old)
	}
}

type diskEntry struct {
	From   string    `json:"from"`
	To     string    `json:"to"`
	Ts     time.Time `json:"ts"`
	Result []byte    `json:"result"` // base64 由 encoding/json 自动处理
}

// readDiskLocked 读磁盘条目（调用方持锁）。
func (c *Cache) readDiskLocked(key string) (*diskEntry, bool) {
	b, err := os.ReadFile(filepath.Join(c.root, key+".json"))
	if err != nil {
		return nil, false
	}
	var ent diskEntry
	if err := json.Unmarshal(b, &ent); err != nil {
		return nil, false
	}
	return &ent, true
}

// writeDiskLocked 落盘条目（调用方持锁）。
func (c *Cache) writeDiskLocked(key, from, to string, result []byte) error {
	if err := os.MkdirAll(c.root, 0o755); err != nil {
		return err
	}
	ent := diskEntry{From: from, To: to, Ts: time.Now(), Result: result}
	b, err := json.Marshal(&ent)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(c.root, key+".json"), b, 0o644)
}

// evictDiskLocked 磁盘条目超限按 ts 淘汰最老（调用方持锁）。
func (c *Cache) evictDiskLocked() {
	entries, err := os.ReadDir(c.root)
	if err != nil || len(entries) <= c.diskCap {
		return
	}
	type item struct {
		path string
		ts   time.Time
	}
	var items []item
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		p := filepath.Join(c.root, e.Name())
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var ent diskEntry
		if json.Unmarshal(b, &ent) != nil {
			continue
		}
		items = append(items, item{path: p, ts: ent.Ts})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ts.Before(items[j].ts) })
	for i := 0; i < len(items)-c.diskCap; i++ {
		_ = os.Remove(items[i].path)
	}
}

// Len 返回内存条目数（诊断/测试）。
func (c *Cache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.mem)
}

// rootForTest 暴露缓存根（测试用）。
func (c *Cache) rootForTest() string { return c.root }

// setCapForTest 收紧容量（测试用，避免 1024 次落盘）。
func (c *Cache) setCapForTest(mem, disk int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.memCap, c.diskCap = mem, disk
	c.evictMemLocked()
	c.evictDiskLocked()
}
