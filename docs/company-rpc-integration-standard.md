# 公司统一 RPC 服务对接说明

本文说明公司业务系统对接内部 RPC 服务时，通常需要遵循的协议、服务发现、代码生成、运行配置和联调约定。

本文的目标是让没有参与原始讨论的开发会话、Codex 会话或新项目，能够根据一份完整的服务交接资料完成接入判断，并知道在缺少哪些信息时必须停止猜测、补齐资料。

## 1. 适用范围

公司统一 RPC 框架约定适用于使用公司基础库发布和治理的内部业务服务。当前二壮数字孪生实时数据使用的是：

```text
协议：Dubbo-Go Triple
服务发现：ZooKeeper
接口契约：protobuf / .proto
客户端：由 protoc 生成的 protobuf 和 Triple 客户端
```

当前项目中的完整示例是 `com.soyoung.primecrm.SdyService`，协议来源为：

```text
proto/soyoung/primecrm/sdy.proto
```

本文不把所有公司 RPC 都假设成 Triple。部分数据服务可能使用 Hprose TCP、HTTP、gRPC 或其他历史协议。每个服务必须在交接资料中明确自己的协议类型。

二壮右侧 T+1 BI 使用的 `dataApi` Hprose TCP 链路就是一个专用数据服务示例，不代表公司统一 Triple 标准。

## 2. 公司统一部分与服务专属部分

接入前先区分哪些信息可以复用，哪些信息必须向服务提供方确认。

| 类别 | 通常可以复用的统一约定 | 每个服务必须单独确认的内容 |
| --- | --- | --- |
| 协议 | 公司常用 Triple、protobuf、ZooKeeper 体系 | 当前服务是否确实使用 Triple |
| 服务发现 | `APP_RUN_ENV` 选择环境；注册中心按环境切换 | 服务的完整接口名、分组、版本和注册键 |
| 客户端 | 公司基础库或兼容的 Dubbo-Go 客户端 | SDK 版本、生成器版本、生成命令 |
| 网络 | 测试和正式环境通常走内网 | 是否需要额外网络策略、端口或白名单 |
| 安全 | 遵循公司运行时 Secret 和身份注入 | TLS/mTLS、Token、调用身份和权限 |
| 运行参数 | 超时、日志、请求链路追踪遵循项目规范 | 服务建议的超时、重试、并发和限流 |
| 数据格式 | protobuf 字段类型和编号不可随意改动 | 业务字段含义、空值口径、枚举和版本兼容 |

不能因为两个服务都使用公司基础库，就推断它们的方法名、字段名、版本、鉴权或数据口径相同。

## 3. 服务方必须提供的交接资料

一份可执行的 RPC 交接资料至少要包含以下内容。

### 3.1 服务身份

```text
服务名称：例如 SdyService
完整接口名：例如 com.soyoung.primecrm.SdyService
服务分组：如有
服务版本：如有
提供方：团队、负责人、变更联系人
代码仓库：可访问的仓库地址或发布包地址
```

完整接口名用于服务发现和客户端初始化，不能只提供一个口头简称。

### 3.2 协议和代码生成

```text
协议：Triple / Hprose / gRPC / HTTP / 其他
序列化：protobuf / JSON / Hessian / 其他
压缩：无 / gzip / snappy / 其他
IDL 文件：.proto 或其他接口描述文件
SDK module：例如 gitlab.sy.soyoung.com/go/...
SDK 版本：明确到 tag、commit 或版本号
protoc 版本：如使用 protobuf
protoc-gen-go 版本
protoc-gen-go-triple 版本
生成命令：必须可以在干净环境复现
```

IDL 文件解决“方法和字段是什么”，SDK 或生成器解决“客户端如何生成和运行”。两者不能互相替代。

### 3.3 服务发现和环境配置

如果服务使用 ZooKeeper，必须提供：

```text
注册中心类型：ZooKeeper
注册中心地址：每个环境分别提供
注册中心协议：zookeeper
注册模式：interface 或其他
接口名、分组、版本：与服务端保持一致
应用名：调用方在注册中心中的消费者名称规则
```

公司统一约定示例：

```text
APP_RUN_ENV=test
test ZooKeeper=10.10.10.100:2181
APP_RUN_ENV=prod
prod ZooKeeper=register-center1.sy.soyoung.com:2181,...
```

ZooKeeper 地址只是注册中心地址，不是业务服务实例地址。客户端应通过注册中心发现具体服务实例。

如果服务是固定 TCP 地址或 Hprose，则必须提供：

```text
环境变量名称
测试地址
预发地址
正式地址
地址协议前缀
端口
是否允许直连
```

不得把测试地址、正式地址和服务发现地址混为一谈。

### 3.4 安全和网络

必须明确：

```text
是否需要 TLS
是否需要 mTLS
证书由谁注入
是否需要 Token、签名或调用方身份
Secret 的名称和注入方式（不能提供 Secret 明文）
调用方需要加入的网络或服务白名单
测试环境是否允许本地调试连接
```

交接文档只登记 Secret 名称、环境变量名称和获取流程，不登记密码、Token、证书私钥或真实业务数据。

### 3.5 方法和数据口径

每个方法至少提供：

```text
方法名
请求字段、类型、是否必填
响应字段、类型、是否可能为空
枚举值和字段含义
时间字段的时区和格式
机构 ID 的身份来源
权限校验规则
空数据与错误数据的区别
数据更新时间和延迟
```

特别需要确认：

- `0` 是真实的零，还是未取到数据。
- `null` 是业务无数据，还是服务未计算。
- 缺少一整行是无数据，还是分页、截断或接口异常。
- 重试是否会重复写入或重复触发业务动作。
- 返回的数据是否已经完成最终汇总。

## 4. 二壮 SdyService 接入实例

### 4.1 公司提供的内容

业务方提供了：

```text
proto/soyoung/primecrm/sdy.proto
```

其中定义：

```protobuf
service SdyService {
  rpc GetQuickMedicalBeautyOverview(...)
  rpc GetQuickMedicalBeautyDutyStaff(...)
  rpc GetQuickMedicalBeautyTrafficFlow(...)
}
```

完整服务名：

```text
com.soyoung.primecrm.SdyService
```

请求参数包含：

```text
tenant_id: int64
date: string
```

### 4.2 项目生成的内容

根据 `.proto` 生成：

```text
internal/digitaltwin/primecrm/sdy.pb.go
internal/digitaltwin/primecrm/sdy_triple.pb.go
```

生成代码不能手工修改。协议变更应先更新 `.proto`，再使用已确认的生成器重新生成。

### 4.3 项目自己开发的内容

项目适配器位于：

```text
internal/digitaltwin/sdyrpc/provider.go
```

适配器负责：

1. 初始化 Triple 消费者。
2. 根据 `APP_RUN_ENV` 选择 ZooKeeper。
3. 配置 `com.soyoung.primecrm.SdyService`。
4. 调用三个 RPC 方法。
5. 将外部响应映射为二壮内部模型。
6. 统一处理超时、初始化失败、空响应和 RPC 异常。

看板业务层只依赖：

```go
type Provider interface {
    GetOverview(ctx context.Context, request Request) (Overview, error)
    GetDutyStaff(ctx context.Context, request Request) (DutyStaff, error)
    GetTrafficFlow(ctx context.Context, request Request) (TrafficFlow, error)
}
```

这样更换 RPC 客户端、服务发现方式或测试桩时，不需要改动看板业务和 HTTP 层。

## 5. 通用接入架构

任何业务系统接入公司 RPC，建议采用下面的分层：

```text
业务页面或业务用例
        ↓
业务服务层：校验、超时、并发、业务错误
        ↓
项目内部 Provider 接口
        ↓
RPC Adapter：生成客户端、服务发现、字段转换
        ↓
公司 RPC 服务
```

不要让页面、控制器或业务规则直接调用生成的 RPC 客户端。这样可以避免外部协议、字段名和基础设施配置扩散到整个项目。

推荐的目录结构：

```text
internal/<domain>/
  models.go       # 项目内部业务模型
  service.go      # 业务规则、超时和错误策略
  provider.go     # Provider 接口
  rpc/<service>/  # RPC 客户端和适配器
  *_test.go       # 映射、错误和契约测试
proto/<company>/<service>/
  *.proto         # 业务方确认过的原始协议
```

## 6. 版本和兼容要求

接入时必须记录以下版本：

```text
Go 版本
公司基础库版本
RPC runtime 版本
protobuf runtime 版本
protoc 版本
protoc-gen-go 版本
protoc-gen-go-triple 版本
IDL 文件 commit 或 digest
```

升级协议时：

1. 新增字段优先使用新的字段编号，不能复用已经删除的字段编号。
2. 不要修改已有字段的类型和编号。
3. 先验证旧客户端能否继续解析新服务响应。
4. 生成代码变更必须和 `.proto` 变更放在同一提交中。
5. 先在测试环境做线协议调用，再进入正式发布。

## 7. 验证和验收要求

每个 RPC 接入至少需要完成四类验证。

### 7.1 编译验证

```text
IDL 能成功生成客户端
项目能成功编译
生成代码和 runtime 版本兼容
```

### 7.2 Provider 单元测试

至少覆盖：

- 请求字段映射正确。
- 响应字段映射正确。
- 空响应被识别为错误。
- RPC 错误带有服务名、方法名和关键请求标识。
- 超时后不会返回伪造数据。
- `0`、`null`、缺少字段的处理符合业务口径。

### 7.3 测试环境联调

必须记录：

```text
测试环境服务地址或注册中心
测试机构 ID
测试日期或业务主键
实际请求摘要
实际响应摘要
调用耗时
错误日志或请求 ID
```

请求和响应需要脱敏，不能把真实用户信息、Token 或完整业务数据提交到仓库。

### 7.4 发布后验证

至少确认：

- 目标实例加载了正确的环境变量。
- 服务能够发现目标 RPC。
- 业务接口返回的数据不是本地模拟值。
- 监控日志能区分初始化失败、服务发现失败、超时和业务错误。
- RPC 服务不可用时，前端会保留旧数据或展示明确的不可用状态。

## 8. Codex 对接新 RPC 时的固定流程

以后新会话接到“对接公司 RPC”的任务，应按以下顺序执行：

1. 读取本项目的 RPC 统一说明和对应契约文件。
2. 判断当前服务是公司统一 Triple，还是其他专用协议。
3. 检查服务方资料是否完整。
4. 缺少服务全名、方法签名、环境配置或 SDK 版本时，先列出资料缺口。
5. 不根据服务简称、旧项目代码或聊天记录猜测接口。
6. 保存原始 `.proto` 或接口描述文件，并记录来源和版本。
7. 生成客户端代码，禁止手工修改生成文件。
8. 在独立 Provider Adapter 中完成字段映射。
9. 用 fake provider 先测试业务层，再做测试环境真实联调。
10. 验证测试环境后，记录部署版本、配置和 RPC 验收结果。
11. 正式发布前再次确认正式环境的 RPC 配置没有回退到测试地址。

## 9. 服务方交接模板

新服务可以直接复制以下清单填写：

```text
服务名称：
完整接口名：
服务负责人：
代码仓库：
协议：
序列化方式：
压缩方式：
IDL 文件或 SDK：
SDK 版本：
生成器版本：
生成命令：

测试环境：
预发环境：
正式环境：
服务发现方式：
注册中心地址：
分组：
版本：
应用名规则：

TLS/mTLS：
调用身份：
Secret 名称：
网络白名单：

方法一：
请求：
响应：
空值口径：
错误码：
超时建议：
重试建议：

测试机构或业务主键：
测试日期：
预期结果：
验收联系人：
```

## 10. 不应放入交接文档的内容

以下内容禁止写入仓库或普通交接文档：

- 明文密码、Token、AccessKey、SecretKey。
- 证书私钥。
- 完整 Cookie 或登录态。
- 未脱敏的用户姓名、手机号、邮箱和业务记录。
- 可直接操作生产数据的 SQL 或高权限账号。
- 未确认的正式环境地址和临时调试地址。

这些信息应通过公司 Secret、权限系统、服务目录或受控的运维流程传递。

## 11. 当前项目的参考文件

- [数字孪生实时 RPC 说明](../internal/digitaltwin/README.md)
- [SdyService 协议](../proto/soyoung/primecrm/sdy.proto)
- [SdyService 适配器](../internal/digitaltwin/sdyrpc/provider.go)
- [实时数据业务服务](../internal/digitaltwin/service.go)
- [T+1 BI 适配器](../internal/digitaltwin/t1bi/provider.go)
- [T+1 BI 业务服务](../internal/digitaltwin/t1bi/service.go)
