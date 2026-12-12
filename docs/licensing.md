# 许可证与第三方署名

ShitBotUltra 家族仓库（Core、CLI、Desktop、Minecraft 与 MC API）均采用 **GNU Affero General Public License v3.0 only**（SPDX 标识：`AGPL-3.0-only`）开源发布，不包含“或更高版本（or later）”的自动升级条款。完整许可证原文保留在各仓库根目录的 [LICENSE](../LICENSE)。

---

## 项目版权与分发约定

```text
Copyright (C) 2026 ShitBot-Team and contributors.
SPDX-License-Identifier: AGPL-3.0-only
```

- **商业使用与源码公开**：AGPL-3.0 允许合法的商业部署与集成。如果你分发本项目（包括修改版本），或对代码进行修改后通过网络向用户提供服务（如 WebUI 或托管控制台），须依照 AGPL-3.0（特别是第 13 条）保留原始版权声明、标明改动并向相关用户提供对应修改版本的完整源代码，不能仅指向官方上游仓库替代。
- **普通版参考与区分**：初代单机版 [hutuyee/ShitBot](https://github.com/hutuyee/ShitBot) 继续保持其原有的 MIT 许可证；Ultra 为全新 Go + C# + Java 重构版本，当前许可证以各仓库根目录 `LICENSE` 为准。

---

## 内置第三方资源声明

我们尊重并保留所有被引入或适配的第三方开源作品署名，详细清单请参阅根目录 [THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md)：

- **图片渲染模板**：内置在线人数、玩家资料卡与性能监控模板适配自 **BaiZhouziYou** 维护的 [EasyBot Image Templates](https://github.com/BaizhouziYou/easybot-image-templates)（`AGPL-3.0-only`，另含上游 `NOTICE.md` 与 `ADDITIONAL_TERMS.md`；随附 `liquidGL`、`html2canvas` 为 MIT，字体 `Noto Sans SC` 为 SIL OFL 1.1），可在模板详情及 WebUI / Desktop 的 **关于与致谢** 页面查看作者与上游链接。
- **前端框架与组件**：WebUI 基于 Vue 3（`3.5.47`，MIT License）、Tailwind CSS v4（`4.3.5`，MIT License）与 `@lucide/vue`（`1.90.0`，ISC License）构建，依赖与许可详情见 [THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md) 及 `web/package-lock.json`。
- **无头浏览器组件**：用户通过 **ChromeHeadlessShell** 一键下载功能获取的浏览器二进制文件仍受 Chromium / Google Chrome for Testing 各自发行条款与声明约束，不并入本仓库的 `AGPL-3.0-only` 源码范围。

---

## 贡献与授权

向本系列仓库提交的代码、文档或静态资源均默认按照各仓库当前的 `AGPL-3.0-only` 许可授权给项目及用户（包含第三方代码时须确保具备合法兼容许可并保留声明）。提交约定与 Pull Request 流程见 [CONTRIBUTING.md](../CONTRIBUTING.md)。
