# Project Rules — xiaomi-mic

## 1. Multi-Agent Orchestration & Delegation

- **Orchestrator (`gemini-4-neon`)**: 负责需求理解、目标拆解、整体架构设计、子智能体任务委派、质量审查验收与最终交付。
- **Coding (`antigravity` / `gemini-4-hydrogen`)**: 所有代码编写、功能实现、代码重构与测试开发任务，均通过子智能体（`delegate_task`）委托给 Antigravity 的 `gemini-4-hydrogen` 模型执行。
- **Web Research & Information Retrieval (`claudeAgent` / `group/smart-split[1m]`)**: 所有网络调查、外部仓库调研、框架/API 检索与资料收集任务，均通过子智能体（`delegate_task`）委托给 Claude 的 `smart-split`（`group/smart-split[1m]`）模型执行。

## 2. Requirement Alignment

- 在承接新需求或启动关键开发任务时，必须先用自己的话清晰复述所理解的**用户目标**，以及用户正试图解决的**核心问题**，确保方向一致后再推进实施。

## 3. Project Scope & Product Principles

- **技术底座**：使用 [egoist/mygo](https://github.com/egoist/mygo) 重写 [HD838A/remote-mic-app](https://github.com/HD838A/remote-mic-app)。
- **核心功能边界（严格精简，只保留最核心能力）**：
  1. 小米系列遥控器的连接与管理（扫描、连接/断开、状态与电量等核心信息）
  2. 音频设备的桥接支持与测试（虚拟/输出音频设备选择、实时音频流桥接、电平/监听测试）
  3. 按键的映射管理与配置（自定义按键行为、快捷动作/系统控制映射与持久化）
  4. 应用设置（偏好配置、重置与状态查看）
  5. 系统权限的授权与获取（蓝牙、麦克风/音频、辅助功能/输入监控等 macOS 权限检测与引导授权）
  6. 启动管理（开机自启动开关与状态同步）
  7. 默认内置中文（简体）与英文双语切换（i18n）
- **原生交互形态**：完全基于 `mygo` 原生组件，设计并实现菜单栏（Menu Bar）托盘快捷操作菜单与菜单栏小窗口（Popover / Menubar Panel）管理，遵循简洁、流畅、低心智负担的用户体验准则。
