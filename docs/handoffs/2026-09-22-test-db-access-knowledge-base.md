# 交接：测试数据库只读/读写权限，交接给「构建诊疗体系知识库」会话

日期：2026-09-22
交接方：二壮项目主会话（四喜）
接收方：构建诊疗体系知识库会话
状态：**骨架已就绪，等待用户给出该会话允许使用的表清单后再定稿归属表**

本文只讲接入方式和权限边界，**不包含任何密码、Token、完整 DSN**。密码走安全渠道或环境变量注入。

---

## 1. 交接目的

「构建诊疗体系知识库」需要一个可以读写的关系库来落它自己的数据（表清单由用户后续指定）。
二壮项目的测试库 `db_pm_erzhuang` 已经存在，可以复用，避免再申请一套实例。

**但这是一个共享库**：同一个库里同时放着二壮业务表、权限/审计表，以及运维同步进来的业务库镜像表。
因此本次交接的本质是「在共享库里划出一块归属边界」，不是「把整个库交出去」。

---

## 2. 连接事实（不含密钥）

| 项 | 值 |
| --- | --- |
| 环境 | 公司测试环境（内网，需连公司 VPN） |
| Host | `polar-dev.rwlb.rds.aliyuncs.com` |
| Port | `3306` |
| Database | `db_pm_erzhuang` |
| 账号 | `u_pm_erzhuang_rw`（当前是二壮测试实例共用的读写账号） |
| 密码来源 | K8s Secret / 安全渠道，**不写入仓库、文档、命令行或聊天** |

正式环境是 `polar-ops.rwlb.rds.aliyuncs.com:3306/db_pm_erzhuang`。
**知识库会话不得以任何方式访问正式环境库**（本机客户端、脚本、Codex 一律禁止）。

已验证的连通性事实（2026-09-22）：

- VPN 启用状态下，`polar-dev.rwlb.rds.aliyuncs.com` 解析为 `10.10.30.172`，TCP 3306 可通。
- Codex 沙箱内 DNS 不通，需要提权执行才能连库。
- 本机**没有** `mysql` / `mysqlsh` / `mycli` / `usql` 客户端。

---

## 3. 本机接入方式（按推荐顺序）

### 方式 A：Go + `go-sql-driver/mysql`（推荐给 Codex 会话）

理由：本仓库的运维 CLI 都走这条路，不需要额外装客户端，依赖 `github.com/go-sql-driver/mysql v1.8.1` 已在 `go.mod` 里。

参照实现：

- `cmd/nvr-snapshot-backfill/main.go`
- `cmd/server/main.go`

约定：

- DSN 从环境变量读，例如 `MYSQL_TEST_DSN`，**不落盘、不进仓库**。
- 只读排查优先用 `SELECT` / `information_schema`。
- 本地 Go 工具链：`/Users/sylar/.local/go1.22.12/bin/go`。

### 方式 B：TablePro GUI（推荐给人做人工排查）

本机 TablePro 已配置直连测试库（host `polar-dev...`，db `db_pm_erzhuang`，user `u_pm_erzhuang_rw`，`sslMode: Preferred`）。
配置文件含凭据，**只读使用，不要外传、不要提交**。

### 方式 C：账号无法拆分，改用流程 + 代码护栏

当前 `u_pm_erzhuang_rw` 是整个测试库唯一的读写账号，**无法按模块拆分**。
知识库会话共用它，等于对该库所有表都有写权限，包括权限表、审计表和运维同步表。

因此隔离不靠数据库权限，靠以下三层：

1. **归属登记**：`docs/mysql-test-table-inventory.md` 是唯一事实来源，由 DBA 专项会话维护。
   没登记的表不许写；需要新增归属时向 DBA 专项提出，不要自行改这份文件。
2. **DDL 归 DBA 专项**：知识库会话不得自行执行 `CREATE TABLE` / `ALTER TABLE` / `DROP TABLE`。
   建表需求交给 DBA 专项出 SQL 文件，再由用户或主会话确认后执行。
   详见 `docs/handoffs/2026-09-22-dba-session-handoff-knowledge-base-schema.md`。
3. **代码层写白名单**：数据库访问收敛到公共 helper，写入前校验目标表在本模块的允许写入清单内。
   纯 `SELECT` 不设限。

共用账号意味着数据库审计里区分不出"谁写的"，所以第 5 节的边界必须靠约定执行，而不是靠报错兜底。

---

## 4. 沙箱与提权注意事项

- Codex 沙箱内无法解析内网 DNS。连库命令需要 `require_escalated`。
- 不要为了绕开限制把 DSN 写进脚本或配置文件。
- 不要 `sudo` 安装 MySQL 客户端来规避环境限制；走方式 A 即可。

---

## 5. 表归属边界

### 5.1 待确认：知识库自有表

用户后续会指定。确认后由 DBA 专项会话在 `docs/mysql-test-table-inventory.md` 定稿归属列，
并在本节同步结果。

初步约定（待确认）：

- 表名统一 `tb_` 前缀。
- 字符集 `utf8mb4` / `utf8mb4_unicode_ci`。
- 知识库会话对**自有表**：只有运行时读写（select / insert / update / delete）。
- **建表和改表不归知识库会话**，由 DBA 专项会话掌握，走第 7 节流程。

### 5.2 只读，禁止写入

以下表二壮代码或运维在维护，知识库会话最多只读：

- `tb_crm_admin_tenant`、`tb_crm_iot_device`、`tb_crm_consulting_room`、`tb_crm_iot_area_device_relation`
  —— 由运维从业务库同步，二壮本身也只读。**禁止 insert / update / delete / ddl**。

### 5.3 完全禁止触碰

- 权限与会话：`tb_users`、`tb_roles`、`tb_permissions`、`tb_user_roles`、`tb_role_permissions`、
  `tb_user_store_scopes`、`tb_user_resource_scopes`、`tb_auth_sessions`
- 审计：`tb_audit_logs`、`tb_asset_access_logs`
- 二壮业务表：`tb_stores`、`tb_store_areas`、`tb_store_design_plans`、`tb_design_plan_*`、
  `tb_ezviz_accounts`、`tb_video_recorders`、`tb_video_channels`、`tb_channel_snapshots`、
  `tb_tasks`、`tb_app_settings`、`tb_operation_logs`、`tb_asset_objects`

原因：这些表有各自的写入路径、幂等逻辑、审计要求和正式环境同步状态，外部写入会破坏数据口径，
并且难以追溯。若知识库确实需要其中某张表的数据，走「二壮侧提供只读接口或视图」，不要直接建外键或直写。

---

## 6. 明确禁止的动作

1. 禁止访问正式环境库 `polar-ops...`，禁止把测试库变更同步到正式库。
2. 禁止 `DROP` / `TRUNCATE` / `DELETE` 全表 / 无 `WHERE` 的 `UPDATE`。
3. 禁止在共享库上执行会清空或重建表的 migration；破坏性集成测试必须使用隔离库（见第 8 节）。
4. 禁止修改 `tb_crm_*` 和 5.3 列出的任何表。
5. 禁止创建跨模块外键指向二壮业务表；共享库内不做强耦合约束。
6. 禁止把密码、DSN、真实用户数据写入仓库、文档、日志或提交历史。
7. 禁止改动 `db_pm_erzhuang` 的库级参数、字符集或账号权限。

---

## 7. 变更流程（DDL / schema）

知识库会话**不自行执行 DDL**，即使是对自己的表。需要建表或改表时：

1. 向 DBA 专项会话提出建表/改表需求，说明用途和字段语义。
2. DBA 专项在 `db/` 下产出 SQL 文件，含影响范围、验证 SQL、回滚方案。
3. 用户或主会话确认后，由 DBA/运维执行。
4. 由 DBA 专项在执行后于 `docs/mysql-test-table-inventory.md` 登记归属。

理由：测试库和正式库按「结构一致」口径管理，任何测试库改动最终都要在正式库重现一次。
不登记的改动会在正式环境同步时漏掉。

---

## 8. 破坏性测试门禁

本仓库已有的门禁模式（`TestMySQLAuthSessionMigrationIntegration`）可以直接复用：

- `*_ALLOW_MIGRATION=1`
- DSN 主机必须精确等于 `polar-dev.rwlb.rds.aliyuncs.com:3306`
- 目标库名必须以 `_migration_test` 结尾，且与 DSN 解析出的库名一致
- 必须提供实例 ID，并与 `@@hostname:@@port` 精确匹配

知识库若要跑清表/重建类测试，请新建一个 `*_migration_test` 结尾的隔离库，**不要占用 `db_pm_erzhuang`**。

---

## 9. 命名与结构规范

- 表名：`tb_` 前缀 + 小写下划线。
- 主键：`id bigint unsigned not null auto_increment`。
- 时间：`datetime(3)`，`created_at` / `updated_at` 默认 `current_timestamp(3)`。
- 字符集：`utf8mb4` / `utf8mb4_unicode_ci`。
- 索引命名：`idx_` / `uq_` / `fk_` 前缀 + 表名 + 字段。
- 不存图片字节、密钥、Token、签名 URL；资产走 OSS 对象键。

---

## 10. 交接后待办

- [ ] 用户给出知识库会话允许使用的表清单 → 定稿第 5.1 节。
- [ ] 把表清单交给 DBA 专项会话：由它登记归属并产出 DDL，见
      `docs/handoffs/2026-09-22-dba-session-handoff-knowledge-base-schema.md`。
- [ ] DDL 执行后由 DBA 专项核对 `information_schema` 与登记表一致。
