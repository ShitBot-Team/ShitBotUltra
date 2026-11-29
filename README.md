# ShitBotUltra

ShitBotUltra 是基于 [ShitBot](https://github.com/hutuyee/ShitBot) 功能重新规划的一个由GoLang写的主程序

> [!Warning]
>
> 请勿在 SnowLuma、LLBot 等第三方项目的社交群中讨论 ShitBotUltra 项目或寻求使用、排障支持，以免违反群规。ShitBot 相关问题请通过本项目的 [GitHub Issues](https://github.com/ShitBot-Team/ShitBotUltra/issues) 反馈。
>
> 本插件由AI辅助完成，如有缺陷可提出
>

## 下载

从 [GitHub Releases](https://github.com/ShitBot-Team/ShitBotUltra/releases) 下载对应的主程序版本

### 适配系统

| 系统      | 状态                                               |
|---------|--------------------------------------------------|
| Windows | ![](https://img.shields.io/badge/Working-469C00) |
| Linux   | ![](https://img.shields.io/badge/Waiting-E6DD09) |
| Mac     | ![](https://img.shields.io/badge/Waiting-E6DD09) |

## Core 控制台

内置控制台覆盖服务器、机器人适配器、消息路由、命令、玩家、绑定、导入、模板与插件管理。

支持 OneBot v11 和 QQ 官方机器人。QQ 官方接入使用独立 AppID / AppSecret，可处理群、C2C、频道和频道私信；具体授权、回复窗口和发送限制见[QQ 官方接入说明](docs/qqofficial.md)。在“消息路由”读取最近观察到的会话，可直接采用平台返回的会话 ID。

- [功能与使用说明](docs/webui.md)
- [按模块扩展页面](docs/webui-development.md)
- [当前实现与验证边界](docs/implementation-status.md)

## 参与贡献

欢迎提交 PR，改进代码、修复问题或补充文档，也欢迎 AI 辅助编写的贡献

**新增功能或修复 Bug，请先在对应组件仓库提交 Issue，让作者了解并沟通后再提交 PR，并在 PR 中关联该 Issue**

一个 PR 聚焦一个明确目的，说明修改原因、影响及实际验证情况；未运行测试时如实注明，具体格式和简明 PR 约定见[贡献指南](CONTRIBUTING.md)

## License

Copyright © 2026 ShitBot-Team and contributors.

AGPL-3.0-only
