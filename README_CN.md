<div align="center">

# E2B on AWS

**在您的 AWS 账户中部署 E2B AI 沙箱**

[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)
[![Platform](https://img.shields.io/badge/Platform-AWS-orange.svg)](https://aws.amazon.com/)
[![CloudFormation](https://img.shields.io/badge/IaC-CloudFormation-purple.svg)](https://aws.amazon.com/cloudformation/)

[English](README.md) | [中文](README_CN.md)

</div>

---

## 📋 目录

- [项目简介](#-项目简介)
- [前置要求](#-前置要求)
- [部署（新建 VPC）](#-部署新建-vpc)
- [部署（使用现有 VPC）](#-部署使用现有-vpc)
- [使用 E2B CLI](#-使用-e2b-cli)
- [使用 Python SDK](#-使用-python-sdk)
- [快照保留](#-快照保留)
- [故障排查](#-故障排查)
- [资源清理](#-资源清理)
- [许可证](#-许可证)

---

## ✨ 项目简介

E2B on AWS 为在您自己的 AWS 账户中运行 AI Agent 沙箱提供了安全、可扩展、可定制的环境。该项目旨在满足组织对 AI 基础设施控制权的需求，同时充分利用 E2B 的沙箱技术进行 AI Agent 开发、测试和部署。

> 如遇问题，请直接提交 PR。特别感谢所有参与项目转型的贡献者。

### 上游版本

代码层（`packages/`、`spec/`、`scripts/`、`tests/`、`firecracker/`）是
[e2b-dev/infra](https://github.com/e2b-dev/infra) 在
[`225f963`](https://github.com/e2b-dev/infra/commit/225f963a8dfbd516ee513b33d5f2846588c2f82c)
处的逐字节副本，有三处例外：本部署不构建、因此不 vendor 的三个包
（`dashboard-api`、`local-dev`、`nomad-nodepool-apm`，三者都不在 `go.work` 中）；
被 `.gitignore` 排除的上游 `.env*` 样例文件；以及为 arm64 从更新的上游提交
[`d01654d8`](https://github.com/e2b-dev/infra/commit/d01654d820d72c5ce37ad2bb3482a7694cd93c78)
原样取来的四个文件——`packages/api/Makefile` 和 `packages/api/docker-bake.hcl`
（api 与 db-migrator 镜像跟随 `BUILD_ARCH`），以及
`packages/orchestrator/pkg/sandbox/fc/kernel_args.go` 及其测试（arm64 guest 不带
x86 专有的内核参数）。该提交的其余改动没有带入。同步的做法是整体替换该层，而不是
往里合并。部署层（CloudFormation、`infra-iac/`、`nomad/`）为本仓库自研。

---

## 📦 前置要求

| 要求 | 说明 |
|---|---|
| **AWS 账户** | 具备相应权限 |
| **域名** | 您拥有的域名（推荐使用 Cloudflare） |
| **Grafana 账户** | *（可选）* 用于监控和日志 |
| **Posthog 账户** | *（可选）* 用于分析 |

<details>
<summary><strong>🔒 生产环境安全检查清单</strong></summary>

部署到生产环境前，请确认已启用以下关键安全和可靠性设置：

- `DB_INSTANCE_BACKUP_ENABLED`
- `RDS_AUTOMATIC_MINOR_VERSION_UPGRADE_ENABLED`
- `RDS_ENHANCED_MONITORING_ENABLED`
- `RDS_INSTANCE_LOGGING_ENABLED`
- `RDS_MULTI_AZ_SUPPORT`
- `S3_BUCKET_LOGGING_ENABLED`
- `IMDSv2 enforced` - 所有 EC2 实例强制要求使用 Instance Metadata Service v2（`HttpTokens: required`）

</details>

---

## 🚀 部署（新建 VPC）

> 如需部署到现有 VPC，请参阅 [部署（使用现有 VPC）](#-部署使用现有-vpc)。
>
> **用 AI Agent 部署**：Agent 按 [docs/agent-deploy-runbook.md](docs/agent-deploy-runbook.md) 用 AWS CLI 部署和销毁整个栈。
>
> 1. 在准备启动 Agent 的终端里，先确认 AWS CLI 能访问目标账号，再把数据库用户名放进环境变量，不要发到对话里：`export DB_USERNAME=<用户名>`。
> 2. 在仓库根目录启动 Agent，发送：`按 docs/agent-deploy-runbook.md 在已有 VPC 里部署一套 E2B。用本机 AWS CLI，profile <profile>，区域 <region>。缺的参数问我。` 新建 VPC 时把「已有 VPC」改成「新 VPC」。
> 3. 回答它的提问：没有默认值的参数它会逐个问你；遇到 GATE（如确认成本、添加 ACM 验证记录和 `*.<BaseDomain>` 记录）会停下等你答复。

### 步骤 1 — 部署 CloudFormation 堆栈

1. 克隆本仓库
2. 打开 AWS CloudFormation 控制台，创建新堆栈
3. 上传 `e2b-setup-env.yml` 文件
4. 配置以下参数：

| 参数 | 说明 |
|---|---|
| **Stack Name** | 小写、最多 19 个字符且包含 `e2b`（例如 `e2b-infra`），见[堆栈名称](#堆栈名称) |
| **VPC Configuration** | 新建 VPC 环境配置 |
| **Environment** | `dev` 或 `prod`（prod 有更严格的资源保护机制） |
| **Architecture** | x64 或 [AWS Graviton](https://aws.amazon.com/ec2/graviton/) |
| **ClientSubnetType** | `Private`（默认）或 `Public`：运行沙箱的宿主机节点放在哪类子网，见[Client 节点放置](#client-节点放置) |
| **Domain** | 您拥有的域名（例如 `example.com`） |
| **EC2 Key Pair** | 用于 SSH 访问的现有密钥对 |
| **AllowRemoteSSHIPs** | SSH 访问的 IP 范围（默认限制为私有网络） |
| **Database Settings** | RDS 密码：8-30 个字符，包含字母和数字 |

5. 填写所有必填字段并启动堆栈

> **提示：** 参阅 [AWS Graviton 技术指南](https://github.com/aws/aws-graviton-getting-started) 了解 Graviton 最佳实践。

#### Client 节点放置

`ClientSubnetType` 决定 client 节点（运行沙箱的宿主机）放在哪里：

| | `Private`（默认） | `Public` |
|---|---|---|
| 子网 | 私有子网 | 公有子网，每个节点一个公网 IP |
| 沙箱出网 | 经 NAT 网关 | 经互联网网关，从节点自己的公网 IP 出去 |
| 来自互联网的入站 | 无 | 无：client 安全组只放行 VPC 内部的流量 |
| 取舍 | 有 NAT 数据处理费，受 NAT 端口数限制 | 没有 NAT 费用和 NAT 端口限制（节点自身的连接跟踪限制仍在）；沙箱流量的出口是各节点自己的地址，而不是固定的 NAT 地址 |

在运行中的栈上切换（client 节点上的沙箱会丢失）：

```bash
# 1. 在栈上记录新值，沿用已部署的模板。
#    以下两种情况跳过这一步：栈是用还没有 ClientSubnetType 的旧模板建的；或者建栈之后
#    Ubuntu AMI 更新了，CloudFormation 要替换堡垒机（stack policy 会拦下这次更新）。
#    terraform 只读第 2 步写的值。
aws cloudformation update-stack --stack-name <stack> --use-previous-template \
  --capabilities CAPABILITY_IAM --parameters \
  $(aws cloudformation describe-stacks --stack-name <stack> \
      --query 'Stacks[0].Parameters[?ParameterKey!=`ClientSubnetType`].ParameterKey' --output text \
    | tr '\t' '\n' | sed 's/.*/ParameterKey=&,UsePreviousValue=true/') \
  ParameterKey=ClientSubnetType,ParameterValue=Public

# 2. 在堡垒机上。部署链从 /opt/config.properties 读这个值，它是建栈时 init 步骤写的。
#    不要为此重跑 --only init：它会按栈输出重写整个文件，把后续步骤追加进去的内容冲掉。
if grep -q '^CFNCLIENTSUBNETTYPE=' /opt/config.properties; then
  sudo sed -i 's/^CFNCLIENTSUBNETTYPE=.*/CFNCLIENTSUBNETTYPE=Public/' /opt/config.properties
else
  echo 'CFNCLIENTSUBNETTYPE=Public' | sudo tee -a /opt/config.properties
fi
sudo bash deploy-all.sh --only terraform

# 3. 替换 client 节点；terraform 应用这个改动时不会自动替换它们。
aws autoscaling terminate-instance-in-auto-scaling-group \
  --instance-id <client-instance-id> --no-should-decrement-desired-capacity
```

如果公有子网和私有子网覆盖的可用区不同（使用现有 VPC 模板时可能出现），Auto Scaling
组会自行在新的可用区之间做重平衡，可能在第 3 步之前就替换掉 client 节点。

**在 `ClientSubnetType` 出现之前创建的栈**，`/opt/config.properties` 里没有
`CFNCLIENTSUBNETTYPE`，用这份代码下一次跑 `deploy-all.sh --only terraform` 时会停在
`prepare.sh`，并列出缺失的键。按这些栈一直以来的值补上即可：
`echo 'CFNCLIENTSUBNETTYPE=Private' | sudo tee -a /opt/config.properties`。

#### Client 机型与模板在哪里构建

沙箱只能跑在与其模板构建时 CPU 型号相同的节点上（以 `/proc/cpuinfo` 里的架构、family、model
为准），否则报 `503 sandbox_no_compatible_node`。client 池用栈参数 `ClientInstanceType` 指定的
机型；留空时为 `r8i.24xlarge`（x86_64）或 `c8g.metal-48xl`（arm64），与 build 池的 `m8i.4xlarge`
（Xeon 6975P-C）或 `c8g.metal-24xl`（Graviton4）CPU 型号相同，所以能匹配。build 池机型在
`infra-iac/terraform/main.tf` 的 `locals` 里设置。

如果 `ClientInstanceType` 的 CPU 与 build 池不同，比如 7 代 `r7i.metal-24xl`，要么给 build 池换一个
CPU 型号相同的机型，要么改为在 client 节点上构建模板，在 terraform 步骤之前写进 `main.tf` 的
`locals`：

```hcl
build_on_client = true
```

client 上的 orchestrator 会在同一个进程里同时运行 template-manager，build 的 Auto Scaling
组缩到 0，`template-manager` job 不再部署。模板构建与沙箱共用 client 节点的 CPU、内存和
`/orchestrator` 磁盘。7 代 client 必须是裸金属：只有 8 代 Intel 支持嵌套虚拟化。

对已运行的栈，这是一次维护操作：期间不要构建模板，client 节点上的沙箱会丢失。新机型按修改
[`ClientSubnetType`](#client-节点放置) 的方式设置：先改栈参数，再改 `/opt/config.properties` 里的
`CFNCLIENTINSTANCETYPE`（terraform 读的是它）。改完 `main.tf` 后：

```bash
sudo bash deploy-all.sh --only terraform   # build 池缩到 0，并写入 build_on_client
# 新机型只作用于新实例：逐台替换 client 节点
# （每台执行 aws autoscaling terminate-instance-in-auto-scaling-group ...），
# 构建之前先确认每台节点的 CPU 型号。
sudo bash deploy-all.sh --only build       # 仅当栈上的 API 早于这个开关时需要
sudo bash deploy-all.sh --only prepare
sudo bash deploy-all.sh --only deploy      # 停掉 template-manager，重新部署 orchestrator
```

只有加入这个开关之后构建的 API 才会把 client orchestrator 识别为 builder。api job 的 spec
没变时 `--only deploy` 不会重启它，所以 `--only build` 之后要逐个重启 api 的 allocation
（`nomad job allocs api`，每个执行 `nomad alloc stop <id>` 并等替代的起来）；在它们换成新构建
之前，模板构建会一直报 `503 Error when getting available build client`。

如果 orchestrator job 没有经过 `--only prepare` 按新设置重新渲染，deploy 步骤会拒绝执行。
在旧 CPU 上构建的模板无法在新 CPU 上运行，需要重新构建。切回独立 build 池的步骤相同，
把 `build_on_client` 改为 `false` 即可。

**用更早的模板创建的栈**，`/opt/config.properties` 里的 `CFNCLIENTINSTANCETYPE` 是当时填的
`ClientInstanceType`，留空的则是 `c5.metal`（x86_64）或 `c7g.metal`（arm64）。terraform 以前忽略
这个值，现在会按它启动节点，所以这些栈下次跑 terraform 步骤之前，先按上面设置新机型的方式把它改成
实际运行的机型（没改过 `main.tf` 就是 `r8i.24xlarge` 或 `c8g.metal-48xl`）。

### 步骤 2 — 验证域名证书

1. 进入 Amazon Certificate Manager (ACM)
2. 找到您的域名证书，记录所需的 CNAME 记录
3. 在 DNS 设置中添加 CNAME 记录（Cloudflare DNS）
4. 等待域名验证完成（通常约 **5 分钟**）

### 步骤 3 — 连接堡垒机

```bash
# 方式 A：使用密钥对 SSH 连接
ssh -i your-key.pem ubuntu@<instance-ip>

# 方式 B：通过 EC2 控制台使用 AWS Session Manager
```

### 步骤 4 — 执行部署（或查看部署进度）

整个引导过程只写一个日志文件 `/tmp/e2b.log`：工具链安装、每一个部署步骤、以及每步的完整输出都在里面：

```bash
sudo su root
tail -f /tmp/e2b.log
```

**如果保持 `AutoDeploy=true`**（默认值），部署链已经在跑，无需再做任何事，看上面的日志即可。

**如果创建栈时把 `AutoDeploy` 设为 `false`**，栈只安装了工具链并克隆了本仓库，没有执行任何部署步骤。剩下的全部步骤由一条命令完成：

```bash
cd /opt/infra/sample-e2b-on-aws
sudo bash deploy-all.sh
```

它执行的步骤与顺序和 `AutoDeploy=true` 完全一致：`init` → `packer` → `terraform` → `init-db` → `build` → `prepare` → `deploy` → `create-template`。每个成功的步骤会写下 `/opt/.e2b-step-<name>.done`，因此某一步失败时，修好原因后直接重跑脚本即可 —— 它会从失败的那一步继续，不会重复已完成的工作。

```bash
sudo bash deploy-all.sh --list             # 列出各步骤及完成情况
sudo bash deploy-all.sh --skip-template    # 部署到 deploy 为止，不构建测试模板
sudo bash deploy-all.sh --only terraform   # 忽略标记，只重跑某一步
sudo bash deploy-all.sh --force            # 清空所有标记，从头再来
sudo bash deploy-all.sh --help
```

> **说明：** 在 `x86_64` 的 `dev` 栈上，完整链约耗时 45 分钟。其中 `build`（编译并推送服务镜像，约 19 分钟）和 `packer`（构建 AMI，约 14 分钟）占绝大部分，其余步骤都在分钟级。

### 步骤 5 — 配置 DNS 记录（Cloudflare）

1. **通配符 DNS**：添加 `*` CNAME 记录，指向 Application Load Balancer (ALB) 的 DNS 名称
2. **Nomad 控制台**：访问 `https://nomad.<your-domain>`
3. **获取 Token**：执行 `cat /opt/config.properties` 获取 Nomad 管理 Token

<details>
<summary><strong>📊 日志与监控（可选）</strong></summary>

日志与监控组件共三个。`deploy-all.sh` 的 deploy 步骤在每个栈上都会部署 Loki 和日志采集器；
为 OTel collector 配置好后端之后，还会部署它（见下文）：

| 组件 | 类型 | 用途 | 端口 |
|---|---|---|---|
| **OTel Collector** | system（全节点） | 通过 OTLP 采集 metrics / traces / application logs | 4317 (gRPC), 4318 (HTTP) |
| **Logs Collector (Vector)** | system（全节点） | 采集 sandbox 内用户日志，转发到 Loki | 30006 |
| **Loki** | service（api 节点） | 日志存储与查询，后端 S3 | 3100 |

**架构：**

```
┌─────────────────────────────┐     ┌──────────────────────┐
│ Go Services (api/orch/proxy)│     │ Sandbox envd         │
│  OTel SDK → gRPC :4317      │     │  HTTP → :30006       │
└──────────┬──────────────────┘     └──────────┬───────────┘
           │                                    │
           ▼                                    ▼
┌──────────────────────┐            ┌──────────────────────┐
│   OTel Collector      │            │   Vector (logs-coll) │
│   Metrics/Traces/Logs │            │   Sandbox 用户日志    │
│   → 客户端点          │            │   → Loki             │
└──────────────────────┘            └──────────┬───────────┘
                                               ▼
                                    ┌──────────────────────┐
                                    │   Loki               │
                                    │   存储：S3 桶         │
                                    └──────────────────────┘
```

#### 部署日志模块

沙箱用户日志是这套系统里唯一**不需要外部后端**的部分：Vector 把日志送进集群内的 Loki，
Loki 存到 S3。deploy 步骤会自动部署这两个 job；如需手动重新部署，先 Loki，因为 Vector 的 sink
要解析 `loki.service.consul`：

```bash
source nomad/nomad.sh          # 导出 NOMAD_ADDR / NOMAD_TOKEN
bash nomad/deploy.sh loki
bash nomad/deploy.sh logs-collector
```

`logs-collector` 是 `system` 类型 job，每个节点一个 alloc —— api、build、沙箱节点都会上报。
存储用 CloudFormation 创建的 Loki 桶 `{stack-name}-loki-{account-id}`；保留策略走 Loki 默认值而非 S3
生命周期，日志量大的话请自行给该桶加 lifecycle 规则。

**即使暂时没有 OTel 后端也建议部署它。** 不部署 `logs-collector` 时，各服务仍会往
`localhost:30006` POST 日志，而那里没人监听，日志行被直接丢弃 —— 之前一次模板构建失败就只
留下 `Build failed: An internal error occurred`，真实原因
（`stat /fc-versions/...: no such file or directory`）被丢掉了。

#### 查询日志

Loki 自身没有 UI，且只监听其 alloc 所在节点的私网地址。在堡垒机上先定位节点，再查 HTTP API：

```bash
source nomad/nomad.sh
ALLOC=$(nomad job status loki | sed -n '/^Allocations/,$p' | awk 'NR==3{print $1}')
NODE=$(nomad alloc status -json "$ALLOC" | jq -r .NodeID)
LOKI=$(nomad node status -json "$NODE" | jq -r .HTTPAddr | cut -d: -f1)

# 当前有哪些标签
curl -s "http://$LOKI:3100/loki/api/v1/labels" | jq -c .data
# ["buildID","category","envID","sandboxID","service","source","teamID"]

# 某个沙箱最近 10 分钟的全部日志
curl -s --get "http://$LOKI:3100/loki/api/v1/query_range" \
  --data-urlencode 'query={sandboxID="<sandbox-id>"}' \
  --data-urlencode "start=$(( $(date +%s) - 600 ))000000000" \
  --data-urlencode 'limit=50' | jq -r '.data.result[]?.values[]?[1]'
```

每行是一个 JSON 对象，含命令行、pid、退出状态、`teamID`、`envID`。用 `{service="envd"}`
可看全部沙箱活动，`{sandboxID="..."}` 收敛到单个沙箱。标签列表为空说明还没有日志到达 ——
要么 `logs-collector` 未部署，要么还没有沙箱运行过。

> 堡垒机上无法解析 Consul DNS，所以这里通过 Nomad 查地址而不是直接用
> `loki.service.consul`。集群内部该域名是可用的，Vector 和 API 用的就是它。

#### 使用客户 OTel 端点部署

把集群的遥测数据指向您自己的 OTLP/HTTP 后端（Grafana Cloud、Datadog、Honeycomb、
New Relic，或自建 collector）。在常规安装完成之后进行：在堡垒机的 `/opt/config.properties`
里加上后端配置，再由 `deploy-all.sh` 渲染并部署 collector。

```bash
cd /opt/infra/sample-e2b-on-aws

# 1. 后端配置。otel_customer_endpoint 填 OTLP/HTTP 基础 URL，exporter 会自己拼上
#    /v1/metrics、/v1/traces、/v1/logs，不要带这些路径。
cat << EOF | sudo tee -a /opt/config.properties
otel_customer_endpoint=https://otlp-gateway-prod-us-east-0.grafana.net/otlp
otel_customer_header_name=Authorization
otel_customer_header_value=Basic <base64(instanceID:token)>
EOF

# 2. 用新配置渲染 job，然后部署
sudo bash deploy-all.sh --only prepare
sudo bash deploy-all.sh --only deploy
```

| 后端 | `otel_customer_header_name` | `otel_customer_header_value` |
|---|---|---|
| Grafana Cloud | `Authorization` | `Basic <base64(instanceID:token)>` |
| Datadog | `DD-API-KEY` | 您的 API key |
| Honeycomb | `x-honeycomb-team` | 您的 ingest key |
| New Relic | `api-key` | 您的 licence key |
| 自建、免认证 | *（两项都不写）* | |

deploy 步骤在部署 collector 之前会先检查配置（Loki 和日志采集器总是先部署），有问题就报错退出，
而不是部署一个起不来、或者发往别处的 collector：

- 配置了 header 时 endpoint 必须是 `https://`（凭证不能明文传输）。`otel_customer_header_name` 和
  `otel_customer_header_value` 要么同时设置，要么都不设。
- endpoint 和 header 取值里不能含引号、反斜杠、`$`、反引号、花括号、控制字符或连续空格：它们会原样
  代入 collector 的 YAML，而 collector 自己还会展开 `${...}`。API key 和 `Basic`/`Bearer` token 不会
  用到这些字符。header 名称只能由字母、数字、`-` 和 `_` 组成。
- 如果上次 prepare 之后又改了 `otel_customer_*` 配置，deploy 会拒绝使用过时的渲染结果，并提示先重跑 prepare。
- collector 是 `system` 类型的 job，`nomad job run` 不会等它就绪，所以 deploy 步骤会一直等到它在每个
  节点上都运行且没有重启。这只能证明 collector 起来了，不代表后端接受了它发送的数据：凭证错误会在
  `nomad alloc logs -stderr <alloc-id>` 里表现为 `Exporting failed`。

要更换后端，追加新的配置行（同名键以最后一次出现的为准），再执行上面两条命令。要去掉 header，把两个 header 键都追加成空值。要关闭 collector，
追加一行 `otel_customer_endpoint=` 后同样执行这两条命令：deploy 步骤会停掉正在运行的 collector，
避免它继续带着旧凭证往旧后端发送数据。没有 `otel_customer_endpoint` 时，deploy 步骤就不部署
collector，新装的栈就是这种状态。

> 这些配置和其他凭证一样存放在 `/opt/config.properties` 里。重跑 init 步骤时会丢失，因为 init 会根据
> 栈的输出重新生成这个文件，之后需要再加一次。

> **暂时没有后端？** 沙箱用户日志不需要它：`logs-collector` 会把日志写入集群内的 Loki，
> deploy 步骤在每个栈上都会部署它。只有 OTel 管道（metrics、traces、服务日志）才必须有一个可发送的端点。

#### 数据流详情

| 数据类型 | 来源 | 管道 | 存储 |
|---|---|---|---|
| **Metrics**（应用） | Go 服务 OTel SDK | → OTel Collector → 客户端点 | 外部 |
| **Metrics**（基础设施） | Nomad `/v1/metrics` | → OTel Collector（Prometheus scrape）→ 客户端点 | 外部 |
| **Traces** | Go 服务 OTel SDK | → OTel Collector → 客户端点 | 外部 |
| **应用日志** | Go 服务 zap logger | → OTel Collector（OTLP log bridge）→ 客户端点 | 外部 |
| **Sandbox 用户日志** | envd → orchestrator | → Vector (:30006) → Loki (:3100) | **S3**（Loki 桶） |

> **注意：** OTel collector 导出的所有 metrics、traces、logs 都带有来源 EC2 主机和可用区的属性
> （`host.id` 为实例 ID，另有 `host.name`、`host.type`、`cloud.availability_zone` 等），取自实例
> 元数据服务。各服务自己上报的节点标识保留在 `nomad.node.id` 里：api、client-proxy、orchestrator
> 是 Nomad 节点 ID，template-manager 是 Nomad 节点名（即实例 ID）；Nomad 自身指标和 collector
> 自监控指标没有 `nomad.node.id`。

> **注意：** Sandbox 用户日志始终走 Vector → Loki → S3，独立于 OTel 管道。Loki S3 桶由 CloudFormation 创建（`{stack-name}-loki-{account-id}`），Terraform 只负责给节点授权访问。

</details>

### 步骤 6 — 测试 E2B

**创建模板：**

```bash
# 在堡垒机上、于仓库根目录（/opt/infra/sample-e2b-on-aws）执行：
# 脚本读取 /opt/config.properties，该文件只存在于堡垒机。

# 从 e2bdev/code-interpreter 创建（x86_64 默认）。该镜像只发布了 linux/amd64，
# 因此 arm64（Graviton）栈默认改用 e2bdev/base，且不设启动命令（没有 Jupyter）。
bash tools/legacy/create_template.sh

# 从 Dockerfile 创建
bash tools/legacy/create_template.sh --docker-file <Docker_File_Path>

# 示例：Desktop
bash tools/legacy/create_template.sh --docker-file test_use_case/Dockerfile/e2b.Dockerfile.Desktop

# 示例：BrowserUse
bash tools/legacy/create_template.sh --docker-file test_use_case/Dockerfile/e2b.Dockerfile.BrowserUse

# 示例：S3FS
bash tools/legacy/create_template.sh --docker-file test_use_case/Dockerfile/e2b.Dockerfile.s3fs

# 示例：Code Interpreter（自定义）
bash tools/legacy/create_template.sh --docker-file test_use_case/Dockerfile/e2b.Dockerfile.code_interpreter

# 从您账户中的 ECR 镜像创建
bash tools/legacy/create_template.sh --ecr-image <ECR_IMAGE_URI>
```

**创建沙箱：**

```bash
# e2b_API：    jq -r .teamApiKey infra-iac/db/config.json（在堡垒机上、于仓库根目录执行）
# template_ID：e2b template list
curl -X POST \
  https://api.<e2bdomain>/sandboxes \
  -H "X-API-Key: <e2b_API>" \
  -H 'Content-Type: application/json' \
  -d '{
    "templateID": "<template_ID>",
    "timeout": 3600,
    "autoPause": true,
    "metadata": { "purpose": "test" }
  }'
```

---

## 🔄 部署（使用现有 VPC）

如果您已有配置好子网的 VPC，请改用 `e2b-setup-env-existing-vpc.yml` 模板。

### 步骤 1 — 部署 CloudFormation 堆栈

1. 打开 AWS CloudFormation 控制台，创建新堆栈
2. 上传 `e2b-setup-env-existing-vpc.yml` 文件（使用 AWS CLI 时见[模板大小](#模板大小)）
3. 配置以下参数：

| 参数 | 说明 |
|---|---|
| **Stack Name** | 小写、最多 19 个字符且包含 `e2b`（例如 `e2b-infra`），见[堆栈名称](#堆栈名称) |
| `ExistingVpcId` | 您现有的 VPC ID |
| `ExistingPrivateSubnet1Id`、`ExistingPrivateSubnet2Id`、`ExistingPrivateSubnet3Id` | 私有子网 ID，三个可用区各一个 |
| `ExistingPublicSubnet1Id`、`ExistingPublicSubnet2Id`、`ExistingPublicSubnet3Id` | 公有子网 ID，在同样的三个可用区中各一个 |
| `PublicAccess` | `public`（默认）或 `private`，必须小写（新建 VPC 模板中是首字母大写）；`private` 时负载均衡器为内部（internal）负载均衡器，位于私有子网 |
| `ClientSubnetType` | `Private`（默认）或 `Public`；`Public` 使用上面三个公有子网，它们必须把 `0.0.0.0/0` 路由到互联网网关 |
| `AllowRemoteSSHIPs` | 允许 SSH 连接堡垒机的 CIDR，堡垒机位于 `ExistingPrivateSubnet1Id`。默认 `10.0.0.0/8`；如果您的 VPC 或管理网络不在这个范围内，请填写自己的范围 |
| `Environment` | `prod`（默认）或 `dev`。`prod` 会为负载均衡器和 Aurora 集群开启删除保护，并让 Nomad server 和 API 节点使用 `m7i.4xlarge` 而不是 `t3.xlarge`（arm64：`m7g.4xlarge` 而不是 `t4g.xlarge`） |
| `BaseDomain` | 您拥有的域名，每个部署都必须不同：`*.<BaseDomain>` 只能指向一个负载均衡器 |
| `DBUsername` | 没有默认值，必须填写 |
| `DBPassword` | 8-30 个字符，只能包含字母和数字，且字母和数字至少各一个 |
| `Architecture`、`KeyName` | 与标准部署相同 |

4. 模板会通过 Lambda 函数自动发现您的 VPC CIDR 块

#### 模板大小

该模板超过了 CloudFormation 对内联模板正文（`--template-body`）51,200 字节的上限。控制台的**上传模板文件**（Upload a template file）依然可用，因为控制台会先把文件存入 S3，再传入它的 URL。使用 AWS CLI 时，请自行上传到 S3 并使用 `--template-url`：

```bash
aws s3 cp e2b-setup-env-existing-vpc.yml s3://<bucket>/
aws cloudformation create-stack --stack-name <stack-name> --capabilities CAPABILITY_IAM \
  --template-url https://<bucket>.s3.<region>.amazonaws.com/e2b-setup-env-existing-vpc.yml \
  --parameters file://<parameters>.json
```

#### 堆栈名称

堆栈名称会进入资源名称和权限，因此必须满足：

- **小写**：它是 S3 桶名的一部分。
- **最多 19 个字符**：目标组名为 `<stack-name>-client-proxy` 和 `<stack-name>-nomad-server`，而目标组名最多 32 个字符。
- **包含 `e2b`**：堡垒机的角色只能创建名称含 `e2b` 的 IAM 角色、实例配置文件、策略和密钥，而 terraform 按 `<stack-name>-...` 为它们命名。
- **不是另一个堆栈的名称加上 `-` 后缀**，例如与 `e2b-prod` 并存的 `e2b-prod-2`：按 `<stack-name>-*` 限定的权限（例如堡垒机对集群节点的 Run Command 权限、节点终止 Auto Scaling 实例的权限）也会覆盖另一个堆栈。

### 步骤 2 — 后续步骤

域名验证、堡垒机访问、DNS 设置、监控和测试均与[标准部署](#步骤-2--验证域名证书)从步骤 2 起的流程相同。其中两条 DNS 记录有时间要求：

- 在堆栈仍在创建时添加 ACM 验证 CNAME（[步骤 2](#步骤-2--验证域名证书)）。证书验证通过之前，堆栈一直处于 `CREATE_IN_PROGRESS`，而部署链要等堆栈创建完成才会开始。
- 在部署链到达 `create-template` 之前，把 `*.<BaseDomain>` 指向负载均衡器（[步骤 5](#步骤-5--配置-dns-记录cloudflare)；堆栈输出 `CFNALBDNS` 即其 DNS 名称）。该步骤会等待 `https://api.<BaseDomain>/health` 五分钟，之后失败。

如果您的 DNS 服务商会代理流量（例如 Cloudflare），请把这些记录设为仅 DNS（DNS-only）。

> **提示：** 现有 VPC 模板使用 Aurora Serverless PostgreSQL 和 Redis Serverless。

#### 同一账户中的第二个堆栈

为它使用单独的 `BaseDomain`，以及不与其他堆栈重叠的名称（见[堆栈名称](#堆栈名称)）。

**ECR 镜像是共享的。** `e2b-core/api`、`e2b-core/db-migrator` 和 `e2b-core/client-proxy` 仓库每个账户只有一份，而不是每个堆栈一份。每个部署的 `build` 步骤都以 `:latest` 推送它们，每个堆栈的这些 job 每次启动都会拉取 `:latest`，因此两个堆栈运行的都是最后推送的那次构建。请让它们保持相同的代码。

**拆除顺序。** 如果一个堆栈运行在另一个堆栈的 VPC 中，请先拆除它。如果先删除拥有该 VPC 的堆栈，它会在另一个堆栈仍在使用时删掉自己的 NAT 网关和路由表，然后在仍被占用的子网上删除失败。在每个堆栈的堡垒机上、于仓库根目录执行 `sudo bash infra-iac/destroy.sh`，除账户中的最后一个堆栈外，都要加上 `--keep-artifacts`。不加该参数时，`destroy.sh` 会删除上述仓库和 `e2bdev/base`，而另一个堆栈仍在使用它们；加上该参数，ECR 仓库和 S3 对象都会保留。

---

## 🖥️ 使用 E2B CLI

```bash
# 安装指南：https://e2b.dev/docs/cli
# 固定为本部署验证过的版本（见下表）。brew 无法指定版本，因此这里不用它。
npm i -g @e2b/cli@2.16.1          # 或每条命令都写成：npx -y @e2b/cli@2.16.1 <命令>

# 导出环境变量
# （从 /opt/config.properties 查询 teamApiKey）
#
# 这里不再设置 E2B_ACCESS_TOKEN：上游已删除 access_tokens 表，本部署不再签发
# sk_e2b_ token。使用 team API key 的命令可正常工作；需要以用户身份认证的命令
# 依赖 auth provider，本部署未运行该组件。
export E2B_API_KEY=xxx
export E2B_DOMAIN="<e2bdomain>"

# 常用命令
e2b template list                 # 列出模板 —— SDK 需要的模板 ID 从这里取
e2b sandbox list                  # 列出所有沙箱
e2b sandbox connect <sandbox-id>  # 连接到沙箱
e2b sandbox kill <sandbox-id>     # 终止沙箱
e2b sandbox kill --all            # 终止所有沙箱
```

### 本部署已验证的客户端版本

| 客户端 | 版本 | 安装方式 |
|---|---|---|
| E2B CLI | `2.16.1` | `npm i -g @e2b/cli@2.16.1` |
| Python SDK `e2b` | `2.46.0` | `pip install e2b==2.46.0 e2b-code-interpreter==2.9.2` |
| Python SDK `e2b-code-interpreter` | `2.9.2` | 同上 —— 两个都要固定，否则依赖会浮动到最新的 `e2b` |
| `envd`（沙箱内 agent，服务端） | `0.7.0` | 由部署链构建，无需手动安装 |

以上针对上游 `225f963` 的代码层验证。`envd` 版本由 API 在每次创建时返回（`envdVersion`），
`e2b sandbox list` 也会显示 —— 这是确认沙箱来自哪个构建最快的办法。

只需要 `E2B_API_KEY` 和 `E2B_DOMAIN`：`e2b sandbox list` 与 `e2b template list` 都在
未设置 `E2B_ACCESS_TOKEN` 的情况下验证通过 —— 上游删除用户 access token 之后，这是本部署
能提供的认证方式。如果 `~/.e2b/config.json` 里存着旧的 E2B Cloud 登录态，每条命令都会先打印
"Your CLI authentication config is deprecated. You have been signed out."。这在本部署下
无害：CLI 不会改动该文件，仍使用上面两个环境变量。

`tools/` 下有两个脚本用于对运行中的部署做 API 验证：

```bash
python3 tools/api-smoke-test.py                  # 认证、模板、沙箱生命周期
python3 tools/api-load-test.py --sandboxes 40    # 并发：突发创建、读扇出、状态翻转
# 加 --replicas <ip:port>,<ip:port> 可同时验证多个 API 副本共享状态
```

两者都自行读取部署链写下的凭据，无需预先 export，并且会清理自己创建的全部沙箱。

---

## 🐍 使用 Python SDK

在任何能解析 `*.<e2bdomain>` 的机器上运行。它固定使用上表的 SDK 版本，走一遍沙箱生命周期：
创建、执行命令、访问外网、写文件、列出、暂停并恢复，再通过 `e2b-code-interpreter` 执行代码。
`uv` 不会污染你的现有环境；用 pip 的话，先安装 `e2b==2.46.0 e2b-code-interpreter==2.9.2`，
再运行同一段脚本。

```bash
export E2B_API_KEY=xxx               # 即 /opt/config.properties 里的 teamApiKey
export E2B_DOMAIN="<e2bdomain>"      # 不设置的话 SDK 会连到 E2B Cloud（api.e2b.app）
export E2B_TEMPLATE=<template_ID>    # 从 `e2b template list` 获取

uv run --no-project --with e2b==2.46.0 --with e2b-code-interpreter==2.9.2 python - <<'EOF'
import os
from e2b import Sandbox
from e2b_code_interpreter import Sandbox as CodeSandbox

template = os.environ["E2B_TEMPLATE"]

sbx = Sandbox.create(template=template, timeout=300)
print("sandbox:", sbx.sandbox_id)
print(sbx.commands.run("echo hello && uname -r").stdout)
print("egress:", sbx.commands.run("curl -s -o /dev/null -w '%{http_code}' https://pypi.org/simple/").stdout)
sbx.files.write("/tmp/hello.txt", "hi")
print("listed:", sbx.sandbox_id in [s.sandbox_id for s in Sandbox.list().next_items()])
sbx.pause()
sbx = Sandbox.connect(sbx.sandbox_id)       # resumes the paused sandbox
print("after resume:", sbx.files.read("/tmp/hello.txt"))
sbx.kill()

code = CodeSandbox.create(template=template, timeout=300)
print("run_code:", code.run_code("21 * 2").text)
code.kill()
EOF
```

部署正常时会输出 `egress: 200`、`listed: True`、`after resume: hi` 和 `run_code: 42`。

与 E2B Cloud 有两处不同，[e2b-cookbook](https://github.com/e2b-dev/e2b-cookbook) 的示例
同样适用 —— 例如 `hello-world-python` 的 `.env.template` 里只有 `E2B_API_KEY`，并且调用的是
不带模板的 `Sandbox.create()`：

- **要设置 `E2B_DOMAIN`。** 不设置时所有请求都发往 `api.e2b.app`，本部署的 key 在那里无效。
- **要传 `template=`。** 不传时 `e2b_code_interpreter` 会请求默认模板 `code-interpreter-v1`，
  本部署没有这个模板，创建会以 404 失败。部署链构建的模板（别名 `test-<时间戳>`）来自
  `e2bdev/code-interpreter`，`e2b.Sandbox` 和 `e2b_code_interpreter.Sandbox` 都能用。
  arm64 栈上它来自 `e2bdev/base`，没有 Jupyter，只能用 `e2b.Sandbox`。

---

## 🗑️ 快照保留

暂停沙箱会把快照写进模板桶，与它所基于的模板构建放在一起，而上游从不删除它——
即使调用 `DELETE /sandboxes/{id}` 也只是隐藏数据库行。`snapshot-retention`
Nomad 任务（`nomad/origin/snapshot-retention.hcl`，由 `tools/snapshot-retention`
构建）每天 03:00 UTC 运行，执行一条策略：

- **最后一次 pause 超过 90 天**的暂停沙箱会被软删：它从 `e2b sandbox list` 消失、
  不能再恢复，效果与通过 API 删除完全相同。
- **再过 7 天**，它的对象从桶里删除、构建记录从数据库删除——但前提是任务已经读取
  所有仍在使用的模板与快照的 header，确认没有谁还引用这些数据块。fork 的 checkpoint、
  快照模板、基于快照模板构建的模板都会让它们的祖先保持存活。模板对象永远不会被碰。
- 通过 API 删除的快照遵循同样的 90 天 / 7 天规则。

为什么用任务而不是 S3 生命周期规则：快照是增量的。新快照的 header 指向旧快照和模板
的数据块，运行中的沙箱按需读取它们。按对象年龄过期会把它们弄坏。

任务默认是**演习模式**：只记录它将要做的每一条 `MARK`、`PURGE`，不改动任何数据。
先看一轮日志，再启用：

```bash
# 立即触发一轮并查看日志
nomad job periodic force snapshot-retention
nomad job status snapshot-retention        # 子任务 -> allocation id
nomad alloc logs <alloc-id>

# 启用删除
echo "RETENTION_APPLY=true" >> /opt/config.properties
bash nomad/prepare.sh
bash nomad/deploy.sh snapshot-retention
```

同一时刻只会有一轮在跑：定时任务活跃期间手工启动的那一轮会立刻退出，并提示
`another snapshot-retention run holds the lock`。

7 天窗口内，清掉快照 env（`MARK` 日志行里的 `env`）上的软删标记即可把沙箱找回来。
后面两个条件防止 id 贴错时把用户有意删除的模板复活：

```sql
UPDATE envs SET deleted_at = NULL
WHERE id = '<env-id>' AND source = 'snapshot' AND deleted_at IS NOT NULL;
```

同一条语句也覆盖任务自身不处理的唯一边界情况：沙箱恰好在被标记的那一刻正在运行，
下次 pause 之后它会保持隐藏。它的对象是安全的——那次 pause 让它们再保留 90 天——
只需清掉软删标记就能重新出现。这类 env 的特征是"软删之后又有了新 build"，不依赖日志
也能列出来：

```sql
SELECT e.id, s.sandbox_id, e.deleted_at
FROM envs e JOIN snapshots s ON s.env_id = e.id
WHERE e.source = 'snapshot' AND e.deleted_at IS NOT NULL
  AND EXISTS (SELECT 1 FROM env_build_assignments a JOIN env_builds b ON b.id = a.build_id
              WHERE a.env_id = e.id AND GREATEST(b.created_at, a.created_at) > e.deleted_at);
```

`RETENTION_DAYS` 与 `PURGE_DELAY_DAYS` 在任务定义里。延迟必须大于沙箱最长存活时间
（`tiers.max_length_hours`），否则任务拒绝运行。

工具针对 vendored 代码层编译，并钉在它已验证过的最新数据库迁移版本上
（`tools/snapshot-retention/schema.go` 里的 `verifiedMigration`）。上游同步带来新迁移后，
工具的 `go test` 会失败直到常量被更新；已部署的二进制遇到更新的 schema 时只做演习并以非零
退出码结束。请把 `tools/snapshot-retention` 构建或测试失败视为同步失败。

---

## 🔧 故障排查

<details>
<summary><strong>No nodes were eligible for evaluation</strong></summary>

在 Nomad Dashboard 中检查节点状态和约束条件。

</details>

<details>
<summary><strong>Driver Failure: Failed to pull from ECR</strong></summary>

**错误信息：** `pull access denied ... Your authorization token has expired`

**解决方案：** 执行 `aws ecr get-login-password --region us-east-1` 获取新的 ECR Token 并更新 HCL 文件。

</details>

如遇其他问题，请联系支持团队。

---

## 🧹 资源清理

拆除一个部署要用两个脚本，按以下顺序执行。两者都在该部署的堡垒机上（见[步骤 3](#步骤-3--连接堡垒机)）、于仓库根目录运行：

```bash
cd /opt/infra/sample-e2b-on-aws
sudo bash infra-iac/destroy.sh       # 先：部署链创建的资源
sudo bash infra-iac/destroy-cnf.sh   # 后：CloudFormation 堆栈
```

两个脚本都会先列出所操作的堆栈、区域和存储桶，再要求输入堆栈名称才继续：`--yes` 跳过这个确认，`--dry-run` 只打印将要删除的内容，`--help` 列出全部选项。任何一步失败时脚本以非零退出码结束，重新运行是安全的。同一账户或同一 VPC 中有两个堆栈时，请按[同一账户中的第二个堆栈](#同一账户中的第二个堆栈)操作：那里说明了先拆哪个堆栈、哪里需要 `--keep-artifacts`。

**1. `destroy.sh`** 按创建的逆序删除部署链创建的资源：

- 停止并清除（purge）Nomad job；
- 删除构建产物：本部署的模板仓库（`e2bdev/base/<templateID>`，ID 从本部署的数据库读取）、`e2bdev/base`，`e2b-core/api`、`e2b-core/db-migrator` 和 `e2b-core/client-proxy` 仓库，模板桶和构建缓存桶中的对象，以及 E2B 桶中的 `fc-*` 前缀。`--keep-artifacts` 跳过这一项，保留 ECR 仓库和 S3 对象（`destroy-cnf.sh` 仍会清空本堆栈的桶）；
- 关闭负载均衡器的删除保护，然后执行 `terraform destroy`：集群的 Auto Scaling 组、启动模板、安全组、IAM 角色和密钥；
- 彻底删除 destroy 只是计划删除的 `<stack-name>-*` 密钥，以便重新部署时可以复用这些名称；
- 在堡垒机上删除生成的文件和步骤检查点，保留 `/opt/config.properties`，但去掉后续步骤追加进去的部分。

它会有意保留 orchestrator AMI（`<stack-name>-orch-*`），并打印注销它、删除其快照的命令；CloudFormation 堆栈不受影响。

**2. `destroy-cnf.sh`** 清空堆栈的四个 S3 桶，然后删除堆栈及其拥有的全部资源：负载均衡器、Aurora、ElastiCache、这些桶、堡垒机及其 IAM 角色，新建 VPC 的堆栈还包括 VPC 和 NAT 网关。Terraform 状态保存在 E2B 桶中，只要它还记录着资源，脚本就拒绝执行（`--force` 会继续执行，这些资源随之成为孤儿），所以要先运行 `destroy.sh`。对 `prod` 堆栈，运行前请先在 RDS 控制台关闭 Aurora 集群的删除保护：`prod` 会开启它，而两个脚本都不会关闭它。

删除是异步的，并且会连同堡垒机一起删除，您的会话随之结束；之后请在 CloudFormation 控制台查看进度。如果堆栈最终处于 `DELETE_FAILED`，常见原因是某个桶在清空之后又写入了新对象：清空它，再删除一次堆栈。

**3. 手动验证**

堆栈删除后，检查以下有意保留的资源：

| 服务 | 检查项 |
|---|---|
| EC2 | `<stack-name>-orch-*` AMI 及其快照：如不再重新部署，用 `destroy.sh` 打印的命令注销并删除 |
| ECR | 使用了 `--keep-artifacts` 时：它保留下来的仓库 |

---

## 🔐 安全

详见 [CONTRIBUTING](CONTRIBUTING.md#security-issue-notifications)。

## 📄 许可证

本项目基于 [Apache-2.0 许可证](LICENSE) 发布。
