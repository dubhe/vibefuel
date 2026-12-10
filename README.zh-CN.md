# ⛽ VibeFuel（中文说明）

**纯本地 AI 订阅实时油表、`<55%` 低缓存止损账本与全终端会话永久归集库。**

[English](./README.md) | 简体中文 | [🌐 在线交互体验与早鸟买断授权](https://vibefuel.pages.dev/)

告别写代码一半突然撞上 `429` 限流、告别每月几百美金订阅周额度白白过期，也别让 Claude Code 的 30 天自动清理删光你的历史对话。**VibeFuel** 以仅 `~6.6 MB` 的纯原生体量常驻 macOS 顶部菜单栏（及终端 CLI / `tmux`），同屏汇总 **Claude Code**、**OpenAI Codex**、**Cursor** 与 **Google Antigravity (Gemini)** 的 `5h` / `7d` / 月度剩余油量、低缓存偷油会话与全端对话归档。

---

## 四大核心能力

1. **独创「时间进度竖线 (`│`)」与余量翻转**：每根油条叠加实时计费周期时间流逝游标——一眼看穿是消耗超速即将撞 `429`，还是**🔥 周额度富余**该赶在重置前多跑重活，支持一键切换「余量% / 已用%」与 4 档刘海屏顶栏样式。
2. **💸 低缓存“偷油会话”自动抓捕 (`<55%` 命中告警)**：自动揪出多轮对话中缓存命中率跌破 `55%` 的异常会话并精确折算浪费美金，提醒及时 `/compact` 或重开会话止损（立省 5 倍额度消耗）。
3. **📦 全终端会话永久归集库 & Cursor SQLite 自动解包**：Claude Code 默认 30 天自动清理旧日志，Cursor 会话被锁在 `state.vscdb` / `store.db` 二进制库中难以检索备份。VibeFuel 一键将四家终端与 IDE 会话增量归集为干净独立的 `.jsonl` 文件（可直存本地目录、iCloud Drive、Obsidian 知识库或 NAS）。
4. **纯原生零依赖、零封号被动采集**：状态栏采用纯 Objective-C (`Cocoa` + `WKWebView`) 渲染，后端为 **100% Go 1.23 标准库零第三方依赖**静态二进制（零 Electron 内存膨胀）；Claude Code 采用官方 `statusLine` 被动钩子，Codex 纯本地只读 `.codex/sessions`，**绝不后台发假请求探活，零封号风险**。

---

## 快速上手

### 方式一：macOS 顶部菜单栏应用一行安装（免 Go 环境、零 Gatekeeper 拦截）

环境要求：macOS 12+（需苹果命令行工具 `xcode-select --install`；本机若未安装 Go，脚本会自动拉取 Release 预编译核心并在本地 1 秒编出免拦截原生 `VibeFuel.app`）：

```bash
curl -fsSL https://raw.githubusercontent.com/dubhe/vibefuel/main/macos/install-mac.sh | bash
```

或从可审计 MIT 源码完整构建：

```bash
git clone https://github.com/dubhe/vibefuel.git
cd vibefuel
./macos/install-mac.sh
```

### 方式二：命令行 CLI、全会话归集与本地 Web 驾驶舱（macOS / Linux）

```bash
make build
./bin/vibefuel init             # 生成默认配置 ~/.config/vibefuel/config.yaml
./bin/vibefuel setup-hooks      # 自动挂载 Claude Code 零封号被动 statusLine 钩子
./bin/vibefuel                  # 终端彩色油表总览 + 智能控速建议
./bin/vibefuel usage week       # 近 7 天 Token 账本与 <55% 低缓存异常排查
./bin/vibefuel archive sync     # 增量归集 Claude/Codex/Cursor(SQLite解包)/Gemini 会话为 .jsonl
./bin/vibefuel archive status   # 查看各工具已永久归集的会话数量与体积
./bin/vibefuel serve            # 启动本地 Web 驾驶舱 http://127.0.0.1:18090
```

#### `tmux` 状态栏集成与离线 Ed25519 授权管理

```tmux
# ~/.tmux.conf
set -g status-interval 10
set -g status-right "#(~/.local/bin/vibefuel --tmux) | %H:%M"
```

```bash
vibefuel license status                # 查看本机单向匿名指纹 vfdev_* 与当前授权档位
vibefuel license activate <激活码>      # 在线核销并签发 <0.1ms 离线 Ed25519 硬件绑定证书
vibefuel license deactivate            # 换电脑时随时自助解绑并释放设备槽位
```

---

## Open-Core 版本对比（一次买断，无月租）

| 功能特性 | **Core (MIT 开源免费)** | **Pro · Solo ($19 早鸟买断)** | **Pro · Multi-Host ($39 买断)** |
| :--- | :---: | :---: | :---: |
| `vibefuel` CLI、`--json`、`--tmux` 与本地 Web 视图 | ✅ | ✅ | ✅ |
| 单机多渠道实时油表（Claude / Codex / Cursor / Antigravity） | ✅ | ✅ | ✅ |
| 自定义 `pricing.override.yaml` 与 20 行外部 JSON 插件协议 | ✅ | ✅ | ✅ |
| 原生 macOS 菜单栏应用（4 档刘海屏样式 + v1.0 公证版 `.dmg`） | 源码构建 | ✅（限 3 台 Mac） | ✅（限 6 台 Mac） |
| **💸 低缓存烧钱会话诊断器（`<55%` 命中告警与浪费折算）** | 14 天试用 / 公测体验 | ✅ | ✅ |
| **🔥 时间进度超速防 429 与周额度富余智能提醒** | 14 天试用 / 公测体验 | ✅ | ✅ |
| **📦 全终端会话永久归集库 & Cursor SQLite 自动解包** | 14 天试用 / 公测体验 | ✅（本地 / iCloud） | ✅（跨机汇总 / NAS） |
| **🌐 多台 Mac + 远端 Linux SSH 主机统一账本 (`peers/*.json`)** | 14 天试用 / 公测体验 | — | ✅（+ 无限 SSH 节点） |

---

## 外部插件扩展（20 行脚本接入任意渠道）

如果你想接入 OpenRouter、DeepSeek、Windsurf 或团队自建私有网关，无需修改主仓代码，只需参考 [`examples/plugins/openrouter-demo.sh`](./examples/plugins/openrouter-demo.sh) 编写简单脚本并在 `~/.config/vibefuel/config.yaml` 配置 `external_providers` 即可无缝显示在同一油表与账本中。

---

## 开源协议

Core 核心引擎与 CLI 基于 [MIT License](./LICENSE) 开源。
