# SuperWare 唯一构建入口（设计文档 §4.1）
# 常用：just gen / just build / just fmt；validate、release 随里程碑加入
# dev-build：Go 插件开发态构建（§7.1），随 plugins/ 落地后实现

# 默认：列出全部 recipe
default:
    @just --list

# 从 schema/ 单源重新生成协议产物（幂等；生成物勿手改，CI 以 git diff --exit-code 校验一致）
gen:
    go run ./tools/protogen all

# 全套构建门禁（§4.4）：vet + 编译 + race 测试
build: vet compile test

vet:
    go vet ./...

compile:
    go build ./...

test:
    go test -race ./...

# 格式化全部 Go 源码
fmt:
    gofmt -w .

# Go 插件开发态构建（§7.1：发布包必须携带预编译 .exe；开发态经此构建，entry 相对路径指向产物）
dev-build:
    @echo "dev-build 随 plugins/ 落地后实现（§7.1）"
