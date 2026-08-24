# BENZHI_README

这是一个基于 Go 实现的后端服务，用于承载 enviro-report-hub 的业务处理、数据管理与稳定运行。

## 项目说明

- 项目：vance1852/enviro-report-hub
- 项目用途：Enviro Report Hub is a Go backend for environmental supervision reports. Residents submit evidence-backed pollution reports, supervisors triage and assign them, inspectors conduct field inspections, and supervisors approve enforcement actions. It is an operational API rather than a generic CRUD service: report, inspection, evidence, enforcement, audit, idempotency, and notification state move together under explicit transactions and state machines.
- Go 工具链：`golang:1.22`
- 前端工具链：无

## 标准构建、运行和测试命令

进入容器后执行：

```bash
# 编译
cd '/app' && GOTOOLCHAIN=local go build ./...

# 启动
cd '/app' && GOTOOLCHAIN=local go run ./cmd/server

# 测试
cd '/app' && GOTOOLCHAIN=local go test ./...
```

## Docker 构建和进入容器

```bash
chmod +x build_benzhi_docker.sh
./build_benzhi_docker.sh benzhi-task-344-amd64 linux/amd64
./build_benzhi_docker.sh benzhi-task-344-arm64 linux/arm64
docker run -it benzhi-task-344-amd64:latest
docker run -it --platform linux/arm64 benzhi-task-344-arm64:latest
```

## 题目验证命令

1. 预期退出码 0：`go test ./internal/service -run '^TestCanceledSubmissionRollsBackAfterFirstWrite$' -count=1`
2. 预期退出码 0：`go test ./...`
3. 预期退出码 0：`GOTOOLCHAIN=local go build -buildvcs=false ./... && GOTOOLCHAIN=local go vet ./...`
