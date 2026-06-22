# War Room

> 基于 [trpc-agent-go](https://git.woa.com/trpc-go/trpc-agent-go) 的 AI 事件指挥官 demo。
> 一条线上告警进来，一位 Commander Agent 并行派 4 个 Scout（Logs / Metrics / Deploy / History），15 秒输出带证据链与置信度的根因报告。

📐 **架构详情请看 [ARCHITECTURE.md](./ARCHITECTURE.md)。** 那是开工前的评审稿，对项目目标、模块、里程碑都有详细说明。

## 状态

- [x] 目录初始化、go.mod、git
- [x] 架构评审稿
- [ ] **M1**：跑通 Anthropic 协议 + 单 LogsScout（待用户确认 ARCHITECTURE.md §10 的 4 个开放问题后开始）
- [ ] M2 / M3 / M4 / M5 / M6（见 ARCHITECTURE §9）

## 快速开始

> 项目尚未开始 M1 实现，下面占位。

```bash
# 设置模型 endpoint
export ANTHROPIC_API_KEY=...
export ANTHROPIC_BASE_URL=https://mydamoxing.cn

# 复现一个剧本
./warroom replay checkout-regression-2026-06
```

## 技术栈

- Go 1.26
- trpc-agent-go v1.10.x
- 模型：Claude Opus 4.8（Anthropic 协议代理）
