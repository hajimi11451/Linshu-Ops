# Tasks: SSH 密码 AES 加密存储

**Input**: `/specs/001-ssh-password-aes-encryption/` 下的设计文档
**Prerequisites**: plan.md, spec.md

## Phase 1：Setup（spec-kit 初始化）

**目标**：补齐规格工件，让 downstream 命令可定位 feature 目录。

- [x] T001 创建 `.specify/feature.json` 指向 `specs/001-ssh-password-aes-encryption`
- [x] T002 创建 `specs/001-ssh-password-aes-encryption/checklists/requirements.md` 规格质量检查清单

## Phase 2：Foundational（加密服务，阻塞所有用户故事）

**目标**：交付 AES 加解密能力与配置绑定，可独立单测验证；密钥校验（US4）在此落地。

- [x] T003 [P] 新增 `EncryptionProperties` 绑定 `encryption.*` 配置，`backend/src/main/java/com/example/backend/config/EncryptionProperties.java`
- [x] T004 新增 `EncryptionService`（密钥加载、AES/CBC/PKCS5Padding 加解密、`AES:` 前缀、无前缀透传、密钥无效抛异常），`backend/src/main/java/com/example/backend/security/EncryptionService.java`
- [x] T005 新增 `EncryptionServiceTest` 单元测试（round-trip、空/null、无前缀透传、随机性、篡改、无效密钥），`backend/src/test/java/com/example/backend/security/EncryptionServiceTest.java`
- [x] T006 运行 `mvn test -Dtest=EncryptionServiceTest` 确认通过

## Phase 3：US1 保存连接时密码加密落库（P1，后续提交）

**目标**：写入口加密，数据库中只存密文。

- [ ] T007 [US1] `DiagnosisService.addConfig` 保存前对非空密码加密，`backend/src/main/java/com/example/backend/service/DiagnosisService.java`
- [ ] T008 [US1] `DiagnosisService.addServerMonitor` 保存前对非空密码加密
- [ ] T009 [US1] `DiagnosisService.saveVerifiedConfig` 保存前对非空密码加密

## Phase 4：US2 使用连接时自动解密（P1，后续提交）

**目标**：SSH 使用前解密，明文不入日志/响应。

- [ ] T010 [US2] `MonitorService.collectServerMetrics` SSH 前解密，`backend/src/main/java/com/example/backend/service/MonitorService.java`
- [ ] T011 [US2] `HealthAlertTask` 读取配置后解密，`backend/src/main/java/com/example/backend/task/HealthAlertTask.java`
- [ ] T012 [US2] `DiagnosisService.buildDiagnosisInfo` SSH 前解密
- [ ] T013 [US2] `listConfigs` 等返回密码的接口脱敏

## Phase 5：US3 存量明文迁移（P1，后续提交）

**目标**：历史明文全部转密文，可重复执行。

- [ ] T014 [US3] 新增 `SshPasswordMigrationTask`：扫描无 `AES:` 前缀的行并加密（幂等），`backend/src/main/java/com/example/backend/task/SshPasswordMigrationTask.java`
- [ ] T015 [US3] 迁移单元测试：混合数据迁移、重复执行幂等

## Phase 6：US4 密钥缺失安全失败（P2）

**目标**：密钥缺失/无效时 fail-fast。

- [ ] T016 [US4] 验证 `EncryptionService` 构造函数对空/非 Base64/非 32 字节密钥抛出明确异常（已在 T004/T005 落地，此处为集成验证）

## 依赖顺序

Phase 1 → Phase 2 → (Phase 3/4/5 可并行于 US1/US2/US3) → Phase 6

## 建议 MVP

仅 Phase 1 + Phase 2（本期交付），即可独立验证加解密核心能力。
