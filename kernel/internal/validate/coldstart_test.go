package validate

// 冷启动瓶颈定位：schema 编译耗时（qri-io/jsonschema UnmarshalJSON）。

import (
	"testing"
	"time"

	"github.com/qri-io/jsonschema"

	"superware/kernel/pkg/protocol"
)

func TestSchemaCompileCost(t *testing.T) {
	raw, err := protocol.SchemaFS.ReadFile("schema/manifest.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	rs, err := loadSchema()
	if err != nil {
		t.Fatal(err)
	}
	first := time.Since(start)
	t.Logf("loadSchema（含文件读 + 编译）: %v", first)

	// 编译本身耗时：手动构造一次新 Schema。
	start = time.Now()
	rs2 := &jsonschema.Schema{}
	if err := rs2.UnmarshalJSON(raw); err != nil {
		t.Fatal(err)
	}
	t.Logf("UnmarshalJSON（编译）: %v", time.Since(start))
	_ = rs
}
