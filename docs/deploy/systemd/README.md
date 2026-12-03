# systemd 服务单元

安装顺序、用户、目录权限、环境和依赖见 [部署指南](../local-and-systemd.md#systemd-installation-example)。
安装前配置对应环境文件，不能以服务启动替代真实业务验收。

- [houfeng-center.service](houfeng-center.service)：Center API 与 SPA。
- [houfeng-content-processor.service](houfeng-content-processor.service)：隔离的附件内容处理进程。
- [houfeng-agent.service](houfeng-agent.service)：受监控主机的 outbound agent。
- [houfeng-agent-updater.service](houfeng-agent-updater.service)：可选的 root 在线升级助手，停止时不应停止 agent。
- [houfeng-agent-updater-recover.service](houfeng-agent-updater-recover.service)：启用在线升级时在 agent 启动前检查恢复状态。
- [houfeng-local-boot@.service](houfeng-local-boot@.service)：可选的托管本机 Compose 启动单次准入；按[托管启动步骤](../local-and-systemd.md#opt-in-managed-local-compose-boot)安装镜像中的单元并配置挂载依赖。
