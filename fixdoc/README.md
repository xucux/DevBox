# 故障档案

| 日期 | 问题 | 范围 |
|---|---|---|
| 2026-12-12 | [外壳界面测试时序和截图定位](./2026-12-12-外壳界面测试时序和截图定位.md) | internal/shell 测试 |
| 2026-12-13 | [会话列表滚动与标题显示](./2026-12-13-会话列表滚动与标题显示.md) | 局域网聊天会话列表、群公告和气泡 |
| 2026-12-13 | [建群取消勾选](./2026-12-13-建群取消勾选.md) | 群聊成员选择表单 |
| 2026-12-13 | [移除待发送附件越界](./2026-12-13-移除待发送附件越界.md) | 局域网聊天输入区 |
| 2026-12-13 | [顶栏更新入口与相邻图标错位](./2026-12-13-顶栏更新入口偏移.md) | internal/shell 自绘标题栏 |
| 2026-12-13 | [翻译页只能配置阿里云的凭证](./2026-12-13-翻译页只能配置阿里云.md) | 翻译页引擎配置入口（`engineDialog`） |
| 2026-12-14 | [斗地主跨节点测试被真实节点干扰](./2026-12-14-斗地主跨节点测试被真实节点干扰.md) | internal/feature/lanchat 测试（`TestDDZAcrossNodes`） |
| 2026-12-14 | [邀请机器人进群后什么都没发生](./2026-12-14-邀请机器人进群后什么都没发生.md) | internal/feature/lanchat 群操作回执与版本门槛 |
| 2026-12-14 | [聊天引用焦点、备注外泄与图片复制/另存](./2026-12-14-聊天引用与图片操作.md) | 局域网聊天引用回复、备注隐私、文件弹窗与待发送图片 |
| 2026-12-14 | [群里 @ 机器人不回复](./2026-12-14-群里艾特机器人不回复.md) | internal/feature/lanchat 触发与回复、internal/aiagent 机器人运行时 |
| 2026-12-14 | [AI 聊天左栏空态文案溢出](./2026-12-14-AI聊天左栏空态文案溢出.md) | internal/feature/aichat 左栏空态（MCP/供应商/机器人） |
| 2026-12-14 | [远端模型弹窗列表不显示](./2026-12-14-远端模型弹窗截图与列表.md) | internal/feature/aichat 远端模型选择弹窗 |
| 2026-12-14 | [群机器人邀请被判重复而回滚](./2026-12-14-群机器人邀请被判重复而回滚.md) | internal/feature/lanchat 群 op 校验（inviteBot/kickBot） |
| 2026-12-14 | [弹窗底部多余关闭按钮](./2026-12-14-弹窗底部多余关闭按钮.md) | lanchat / translate / shell 弹窗 footer |
| 2026-12-14 | [内联思考标签被当正文](./2026-12-14-内联思考标签被当正文.md) | internal/aiagent 协议解析（`<think…>` 切分） |
| 2026-12-14 | [供应商输入框缺少标题](./2026-12-14-供应商输入框缺少标题.md) | internal/feature/aichat 供应商详情表单 |
| 2026-12-14 | [主人的消息无法触发自己的机器人（三入口）](./2026-12-14-群主人艾特自己的机器人不回复.md) | internal/feature/lanchat 机器人触发守卫与主人发消息入口 |
| 2026-12-15 | [右键删除会话直接闪退](./2026-12-15-右键删除会话闪退.md) | internal/feature/lanchat 会话列表帧内快照与右键菜单回调 |
| 2026-12-15 | [局域网聊天顶部常驻 canceled 错误条](./2026-12-15-聊天顶部canceled错误条.md) | internal/feature/lanchat 文件传输失败/取消提示改自动消失 toast |
| 2026-12-15 | [笔记导出仍弹系统原生保存对话框](./2026-12-15-笔记导出改用内置保存选择器.md) | internal/kit 新增内置保存选择器；internal/feature/notes 导出改走内置选择器 |
| 2026-12-16 | [删除会话连带删除聊天记录](./2026-12-16-删除会话连带删除聊天记录.md) | internal/feature/lanchat 会话删除改隐藏保留记录、重新进入/新消息恢复、H5 列表过滤 |
| 2026-12-16 | [交叉架构构建时产物版本自检失败](./2026-12-16-交叉架构构建版本自检失败.md) | scripts/build.sh、scripts/build.ps1 的 `-version` 自检补上宿主架构比较 |
| 2026-12-16 | [本地备份历史同秒排序](./2026-12-16-本地备份历史同秒排序.md) | internal/feature/backup `listLocalBackups` 同 ModTime 按文件名后缀序号倒排 |
| 2026-12-16 | [群聊点头像私聊闪退](./2026-12-16-群聊点头像私聊闪退.md) | internal/feature/lanchat 消息列表帧内快照、头像点击延后到帧首切换私聊 |
| 2026-12-16 | [文件传输错误仍挂在聊天顶部错误条](./2026-12-16-文件传输错误改为toast.md) | internal/feature/lanchat 文件接收离线/预处理/取消失败改走 toast，不写 errText |
| 2026-12-16 | [聊天顶部 errorBar 常驻错误全部替换为 toast](./2026-12-16-聊天错误提示全部改toast.md) | internal/feature/lanchat 移除 errorBar/errText，全部错误提示统一走 toast，applyAndSave 返回 bool |
| 2026-12-16 | [其他模块顶部 errorBar 统一改为 toast](./2026-12-16-其他模块错误条统一改toast.md) | aichat/backup/clipboard/env/git/manual/net/power/process/recommend/sticky/tools/mcp 移除 alert 错误条，新增 kit.DrainErrorToast/ToasterOnce |
| 2026-12-16 | [macOS 命令面板快捷键测试](./2026-12-16-macOS命令面板快捷键测试.md) | internal/shell 测试改用 `ui.Primary`（mac 为 ⌘K） |
| 2026-12-16 | [发送与预览图片不支持 GIF 动图](./2026-12-16-发送与预览图片不支持GIF动图.md) | internal/feature/lanchat 发送图片保留 GIF、气泡与预览逐帧播放动图 |
| 2026-12-17 | [笔记撤销串篇与自动保存默认开启](./2026-12-17-笔记撤销串篇与自动保存默认开启.md) | internal/feature/notes 按篇独立编辑器/撤销栈、手动保存默认关闭自动保存、历史快照与 40% 删除告警 |
| 2026-12-17 | [更新下载跨线程读界面状态](./2026-12-17-更新下载跨线程读界面状态.md) | internal/shell 更新下载快照开关字段、internal/core/update ShareStore 版本校验与扫描刷新 |
| 2026-12-18 | [AI 聊天区域被长内容挤宽](./2026-12-18-AI聊天被长消息挤宽.md) | internal/feature/aichat 聊天右列改 ui.Container、气泡/工具卡/机器人试聊的 ui.Text+OverflowWrap 改 ui.Wrap 折行 |
| 2026-12-18 | [AI 聊天上下文滞后一轮与首条 400](./2026-12-18-AI聊天上下文滞后一轮.md) | internal/feature/aichat sendChat 先写本轮消息再取历史；切换/新建会话 abortRun 取消在途请求并递增 runID |
| 2026-12-18 | [运行期内存占用偏大](./2026-12-18-运行期内存占用偏大.md) | internal/feature/lanchat 图片/缩略图/GIF 位图缓存加 LRU 与字节预算、Messages/Files 改游标倒序扫描；cmd/devbox 设 GOMEMLIMIT=300MB |
| 2026-12-18 | [机器人失败气泡覆盖用例在 CI 假失败](./2026-12-18-机器人失败气泡覆盖用例CI假失败.md) | internal/feature/lanchat 测试：失败→再触发用例改挂起第二次生成消除瞬态竞态；botE2EFeature 用序列化 Post 模拟窗口线程消除数据竞争 |
| 2026-12-23 | [镜像地址下拉与 ghfast.top 下线](./2026-12-23-镜像地址下拉与ghfast下线.md) | internal/shell 更新设置镜像地址预设下拉与自定义输入、internal/core 默认镜像迁移 |
| 2026-12-30 | [打开链接偶发主程序退出](./2026-12-30-打开链接偶发主程序退出.md) | internal/feature/lanchat 链接确认框改后台线程调用 `app.OpenURL` |
| 2026-12-30 | [接收文件报发送方本机路径不存在](./2026-12-30-接收文件报发送方路径不存在.md) | internal/feature/lanchat 易失路径发送前复制、源缺失改稳定原因码与本地化提示 |
| 2026-12-30 | [文件占用查询目录误报权限不足](./2026-12-30-文件占用查询目录误报权限不足.md) | internal/platform/filelock_windows.go 目录查询只注册普通文件；internal/app/boot.go 已提权时不再注入进程页提权入口 |
| 2026-12-31 | [抓包耗时断言在 Windows 上为 0](./2026-12-31-抓包耗时断言在Windows上为0.md) | internal/feature/proxy 测试：去掉 `Duration > 0` 断言（Windows 时钟粒度 ~0.5ms 使亚毫秒请求合法为 0） |
| 2027-01-01 | [PQC 界面用例在 CI 失败](./2027-01-01-PQC界面用例在CI失败.md) | internal/feature/tools 测试：`TestPQCUI` 暂时 `t.Skip`，避开 Linux 首帧文本度量差异 |
