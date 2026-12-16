# RPC 契约清单

本目录保存可供 Codex、开发者和代码审查使用的 RPC 机器可读契约。

每个服务一份 YAML 文件。YAML 只记录接口和运行约定，不记录密码、Token、证书私钥或真实业务数据。

## 文件命名

```text
<业务域>-<服务名>.yaml
```

例如：

```text
sdy-service.yaml
t1-bi-data-api.yaml
```

## 最低字段

```yaml
name: 服务名称
protocol: triple
serialization: protobuf
interface: 完整接口名
source:
  idl: 原始协议文件
  version: commit 或版本号
discovery:
  type: zookeeper
runtime:
  environments: {}
methods: []
verification: {}
```

## 使用规则

1. 对接新 RPC 前先检查是否存在对应契约文件。
2. 契约文件缺少协议、服务名、方法签名或环境配置时，先补资料，不猜实现。
3. `.proto`、生成代码和契约文件的版本应能相互对应。
4. 地址可以登记为环境变量名或非敏感地址；Secret 只登记 Secret 名称。
5. 接口变更时更新 `source.version`、方法字段和验证记录。
6. 契约文件不能替代服务方正式文档，最终以服务方已确认的协议为准。

## 当前示例

- [SdyService Triple RPC](./sdy-service.yaml)
- [T+1 BI DataAPI](./t1-bi-data-api.yaml)
