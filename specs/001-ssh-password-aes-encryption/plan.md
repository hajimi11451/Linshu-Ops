# Implementation Plan: SSH 密码 AES 加密存储

**Branch**: `001-ssh-password-aes-encryption`
**Spec**: [spec.md](./spec.md)
**Created**: 2026-08-23

## 概述

将 `componentconfig.password` 由明文改为 AES-256 密文存储。核心是新增 `EncryptionService`（AES/CBC/PKCS5Padding），并在 `ComponentConfig` 的写入入口加密、SSH 读取出口解密，最后用幂等迁移任务处理存量明文。本期先交付 Phase 1（加密服务 + 配置 + 单元测试），Phase 2/3（集成与迁移）随后续提交落地。

## 技术上下文

**语言/版本**：Java 17，Spring Boot 3.4.x
**主要依赖**：javax.crypto（JDK 内置）、Spring `@ConfigurationProperties`、JUnit 5 + AssertJ
**存储**：MySQL（`componentconfig` 表），MyBatis-Plus
**测试**：`mvn test`，纯单元测试（不依赖数据库/网络）
**目标平台**：Linux 服务器（JDK 17）

## 宪法检查

*门禁：必须在 Phase 0 之前通过。*

- [x] 安全优先：密文存储、fail-fast、明文不入日志/响应
- [x] 可回退：`AES:` 前缀 + 无前缀透传，兼容历史明文；迁移幂等
- [x] 可测试：EncryptionService 纯函数式，单测覆盖
- [x] 向后兼容：透传逻辑保证未迁移数据仍可读

## 项目结构

### 文档（本功能）

```
specs/001-ssh-password-aes-encryption/
├── plan.md
├── spec.md
└── tasks.md
```

### 源码（仓库根）

```
backend/src/main/java/com/example/backend/
├── config/EncryptionProperties.java      # 新增：encryption.* 配置绑定
├── security/EncryptionService.java       # 新增：AES 加解密
├── service/DiagnosisService.java         # 修改：写入口加密（Phase 2）
├── service/MonitorService.java           # 修改：读出口解密（Phase 2）
├── task/SshPasswordMigrationTask.java    # 新增：存量迁移（Phase 3）
backend/src/test/java/com/example/backend/
└── security/EncryptionServiceTest.java   # 新增：单元测试
```

## 阶段（Phase）

### Phase 0：调研（已完成）

- 确认现有明文写入点：`DiagnosisService.addConfig / addServerMonitor / saveVerifiedConfig`。
- 确认现有明文读取点：`MonitorService.collectServerMetrics`、`HealthAlertTask`、`DiagnosisService.buildDiagnosisInfo`。
- 确认配置已预留：`application.yml` 中 `encryption.key / algorithm / iv-length`，`.env.example` 已含 `ENCRYPTION_KEY`。

### Phase 1：加密服务与单元测试（本期交付）

1. 新增 `EncryptionProperties` 绑定 `encryption.*`。
2. 新增 `EncryptionService`：密钥加载、AES/CBC/PKCS5Padding 加解密、`AES:` 前缀、无前缀透传、fail-fast。
3. 新增 `EncryptionServiceTest` 单元测试。
4. 运行 `mvn test` 通过。

### Phase 2：读写集成（后续）

1. `DiagnosisService` 三处写入口在保存前加密非空密码。
2. `MonitorService` / `HealthAlertTask` / `DiagnosisService.buildDiagnosisInfo` 在 SSH 前解密。
3. 接口返回前对密码字段脱敏。

### Phase 3：存量迁移（后续）

1. 新增 `SshPasswordMigrationTask`（幂等：只迁移无 `AES:` 前缀的行）。
2. 迁移后验证 + 备份/回滚说明。

## 复杂度追踪

无额外复杂度。密钥来自环境变量，密钥轮换（re-encrypt）暂不在本期范围。
