<div align="center">

# E2B on AWS

**Deploy E2B AI Sandboxes in Your Own AWS Account**

[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)
[![Platform](https://img.shields.io/badge/Platform-AWS-orange.svg)](https://aws.amazon.com/)
[![CloudFormation](https://img.shields.io/badge/IaC-CloudFormation-purple.svg)](https://aws.amazon.com/cloudformation/)

[English](README.md) | [中文](README_CN.md)

</div>

---

## 📋 Table of Contents

- [Introduction](#-introduction)
- [Prerequisites](#-prerequisites)
- [Deployment (New VPC)](#-deployment-new-vpc)
- [Deployment (Existing VPC)](#-deployment-existing-vpc)
- [Using E2B CLI](#-using-e2b-cli)
- [Using the Python SDK](#-using-the-python-sdk)
- [Snapshot Retention](#-snapshot-retention)
- [Troubleshooting](#-troubleshooting)
- [Resource Cleanup](#-resource-cleanup)
- [License](#-license)

---

## ✨ Introduction

E2B on AWS provides a secure, scalable, and customizable environment for running AI agent sandboxes in your own AWS account. This project addresses the growing need for organizations to maintain control over their AI infrastructure while leveraging the power of E2B's sandbox technology for AI agent development, testing, and deployment.

> If you encounter any issues, please submit a PR directly. Special thanks to all contributors involved in the project transformation.

### Upstream version

The code layer (`packages/`, `spec/`, `scripts/`, `tests/`, `firecracker/`) is a
byte-for-byte copy of
[e2b-dev/infra](https://github.com/e2b-dev/infra) at
[`225f963`](https://github.com/e2b-dev/infra/commit/225f963a8dfbd516ee513b33d5f2846588c2f82c),
with three exceptions: three packages this deployment does not build and so does
not vendor (`dashboard-api`, `local-dev`, `nomad-nodepool-apm` — none of them
appear in `go.work`); upstream's `.env*` samples, which `.gitignore` excludes;
and four files taken as they are from the later upstream commit
[`d01654d8`](https://github.com/e2b-dev/infra/commit/d01654d820d72c5ce37ad2bb3482a7694cd93c78)
for arm64 — `packages/api/Makefile` and `packages/api/docker-bake.hcl` (the api
and db-migrator images follow `BUILD_ARCH`), and
`packages/orchestrator/pkg/sandbox/fc/kernel_args.go` with its test (no x86-only
kernel parameters on arm64 guests). The rest of that commit is not carried. A
sync replaces that layer wholesale rather than merging into it. The
deployment layer (CloudFormation, `infra-iac/`, `nomad/`) is specific to this
repository.

---

## 📦 Prerequisites

| Requirement | Description |
|---|---|
| **AWS Account** | With appropriate permissions |
| **Domain Name** | A domain you own (Cloudflare recommended) |
| **Grafana Account** | *(Optional)* For monitoring and logging |
| **Posthog Account** | *(Optional)* For analytics |

<details>
<summary><strong>🔒 Production Security Checklist</strong></summary>

Before deploying to production, verify these critical security and reliability settings are enabled:

- `DB_INSTANCE_BACKUP_ENABLED`
- `RDS_AUTOMATIC_MINOR_VERSION_UPGRADE_ENABLED`
- `RDS_ENHANCED_MONITORING_ENABLED`
- `RDS_INSTANCE_LOGGING_ENABLED`
- `RDS_MULTI_AZ_SUPPORT`
- `S3_BUCKET_LOGGING_ENABLED`
- `IMDSv2 enforced` - Instance Metadata Service v2 is required on all EC2 instances (`HttpTokens: required`)

</details>

---

## 🚀 Deployment (New VPC)

> To deploy into an existing VPC instead, see [Deployment (Existing VPC)](#-deployment-existing-vpc).
>
> **Deploy with an AI agent.** The agent follows [docs/agent-deploy-runbook.md](docs/agent-deploy-runbook.md) to deploy and tear down the stack with the AWS CLI:
>
> 1. In the shell you will start the agent from, check that the AWS CLI reaches the target account, then put the DB user name in an environment variable, so it does not go into the chat: `export DB_USERNAME=<name>`.
> 2. Start the agent in the repository root and send: `Deploy E2B into an existing VPC following docs/agent-deploy-runbook.md. Use the local AWS CLI, profile <profile>, region <region>. Ask me for any missing parameter.` For a new VPC, write "into a new VPC".
> 3. Answer its questions: it asks for every parameter without a default, and stops for your answer at each GATE, such as the cost, the ACM validation record and the `*.<BaseDomain>` record.

### Step 1 — Deploy CloudFormation Stack

1. Clone this repository
2. Open AWS CloudFormation console and create a new stack
3. Upload the `e2b-setup-env.yml` file
4. Configure the following parameters:

| Parameter | Description |
|---|---|
| **Stack Name** | Lowercase, at most 19 characters and containing `e2b` (e.g., `e2b-infra`), see [Stack name](#stack-name) |
| **VPC Configuration** | New VPC environment configuration |
| **Environment** | `dev` or `prod` (prod has stricter resource protection) |
| **Architecture** | x64 or [AWS Graviton](https://aws.amazon.com/ec2/graviton/) |
| **ClientSubnetType** | `Private` (default) or `Public`: which subnets the sandbox host nodes run in, see [Client node placement](#client-node-placement) |
| **Domain** | A domain you own (e.g., `example.com`) |
| **EC2 Key Pair** | Existing key pair for SSH access |
| **AllowRemoteSSHIPs** | IP range for SSH access (defaults to private networks) |
| **Database Settings** | RDS password: 8-30 characters with letters and numbers |

5. Complete all required fields and launch the stack

> **Note:** See [AWS Graviton Technical Guide](https://github.com/aws/aws-graviton-getting-started) for Graviton best practices.

#### Client node placement

`ClientSubnetType` decides where the client nodes - the hosts that run the sandboxes - live:

| | `Private` (default) | `Public` |
|---|---|---|
| Subnets | Private subnets | Public subnets, one public IP per node |
| Sandbox egress | Through the NAT gateway | Out through the internet gateway, from the node's own public IP |
| Inbound from the internet | None | None: the client security group admits traffic from inside the VPC only |
| Trade-off | NAT data-processing charges and NAT port limits apply | No NAT charge or NAT port limit (the node's own connection tracking still applies); sandbox traffic leaves from each node's address rather than a fixed NAT address |

To change it on a running stack (sandboxes on the client nodes are lost):

```bash
# 1. Record the new value on the stack, keeping the deployed template.
#    Skip this step if the stack was created from a template without
#    ClientSubnetType, or if CloudFormation wants to replace the bastion because
#    the Ubuntu AMI moved on since the stack was created (the stack policy stops
#    that update). terraform only reads what step 2 writes.
aws cloudformation update-stack --stack-name <stack> --use-previous-template \
  --capabilities CAPABILITY_IAM --parameters \
  $(aws cloudformation describe-stacks --stack-name <stack> \
      --query 'Stacks[0].Parameters[?ParameterKey!=`ClientSubnetType`].ParameterKey' --output text \
    | tr '\t' '\n' | sed 's/.*/ParameterKey=&,UsePreviousValue=true/') \
  ParameterKey=ClientSubnetType,ParameterValue=Public

# 2. On the bastion. The chain reads the value from /opt/config.properties, which
#    the init step wrote when the stack was created. Do not rerun --only init for
#    this: it rewrites the file from the stack outputs and drops what later steps
#    appended to it.
if grep -q '^CFNCLIENTSUBNETTYPE=' /opt/config.properties; then
  sudo sed -i 's/^CFNCLIENTSUBNETTYPE=.*/CFNCLIENTSUBNETTYPE=Public/' /opt/config.properties
else
  echo 'CFNCLIENTSUBNETTYPE=Public' | sudo tee -a /opt/config.properties
fi
sudo bash deploy-all.sh --only terraform

# 3. Replace the client nodes; terraform applies the change without refreshing them.
aws autoscaling terminate-instance-in-auto-scaling-group \
  --instance-id <client-instance-id> --no-should-decrement-desired-capacity
```

If your public and private subnets cover different Availability Zones (possible
with the existing-VPC template), the Auto Scaling group rebalances across the new
zones by itself and may replace client nodes before step 3.

**Stacks created before `ClientSubnetType` existed** have no `CFNCLIENTSUBNETTYPE`
in `/opt/config.properties`, so the next `deploy-all.sh --only terraform` with this
code stops in `prepare.sh`, naming the missing key. Add it with the value those
stacks always had: `echo 'CFNCLIENTSUBNETTYPE=Private' | sudo tee -a /opt/config.properties`.

#### Client CPU and where templates are built

A sandbox only runs on the CPU model its template was built on (architecture,
family and model as `/proc/cpuinfo` reports them); on any other node it fails with
`503 sandbox_no_compatible_node`. The client pool runs the stack's
`ClientInstanceType`; left empty, that is `r8i.24xlarge` (x86_64) or
`c8g.metal-48xl` (arm64), the same CPU model as the build pool's `m8i.4xlarge`
(Xeon 6975P-C) or `c8g.metal-24xl` (Graviton4), so they match. The build types
are set in the `locals` of `infra-iac/terraform/main.tf`.

If `ClientInstanceType` names a CPU the build pool does not run, for example a
7th-generation `r7i.metal-24xl`, either give the build pool a type with the same
CPU model or build the templates on the client nodes, set in the `locals` of
`main.tf` before the terraform step:

```hcl
build_on_client = true
```

The client orchestrator then runs template-manager in the same process, the build
Auto Scaling group goes to zero and the `template-manager` job is not deployed.
Builds use the client nodes' CPU, memory and `/orchestrator` disk alongside the
sandboxes. A 7th-generation client has to be bare metal: only 8th-generation
Intel offers nested virtualization.

On a running stack this is a maintenance change: no template builds while it
runs, and the sandboxes on the client nodes are lost. Set a new client type the
way [`ClientSubnetType`](#client-node-placement) is changed - on the stack, then
as `CFNCLIENTINSTANCETYPE` in `/opt/config.properties`, which is what terraform
reads - edit `main.tf`, then:

```bash
sudo bash deploy-all.sh --only terraform   # build pool to 0, writes build_on_client
# A new client type only reaches new instances: replace every client node
# (aws autoscaling terminate-instance-in-auto-scaling-group ... per node) and
# check the CPU model on each before building anything.
sudo bash deploy-all.sh --only build       # only if the stack's API predates this switch
sudo bash deploy-all.sh --only prepare
sudo bash deploy-all.sh --only deploy      # stops template-manager, redeploys the orchestrator
```

The API finds the client orchestrators as builders only from the build that added
this switch on. `--only deploy` leaves an api job whose spec did not change
running, so after `--only build` restart the api allocations one at a time
(`nomad job allocs api`, then `nomad alloc stop <id>` per allocation, waiting for
its replacement) - templates keep failing with `503 Error when getting available
build client` until they run the new build.

The deploy step refuses to run if the orchestrator job was not re-rendered by
`--only prepare` for the new setting. Templates built on the old CPU do not run on
the new one: rebuild them. Switching back is the same steps with
`build_on_client = false`.

**Stacks created from an earlier template** carry `ClientInstanceType` as
`CFNCLIENTINSTANCETYPE` in `/opt/config.properties`, or `c5.metal` (x86_64) /
`c7g.metal` (arm64) where it was left empty. Terraform ignored that value until
now and launches it from here on, so before their next terraform step set it to
the type they run - `r8i.24xlarge` / `c8g.metal-48xl` unless `main.tf` was
edited - the way a new type is set above.

### Step 2 — Validate Domain Certificate

1. Navigate to Amazon Certificate Manager (ACM)
2. Find your domain certificate and note the required CNAME record
3. Add the CNAME record to your DNS settings (Cloudflare DNS)
4. Wait for domain validation (typically **5 minutes**)

### Step 3 — Connect to Bastion Machine

```bash
# Option A: SSH with your key pair
ssh -i your-key.pem ubuntu@<instance-ip>

# Option B: AWS Session Manager from the EC2 console
```

### Step 4 — Run the Deployment (or Watch It Run)

The whole bootstrap writes to a single log, `/tmp/e2b.log` — the toolchain
install, every deployment step, and the output of each step:

```bash
sudo su root
tail -f /tmp/e2b.log
```

**If you left `AutoDeploy=true`** (the default), the chain is already running and
there is nothing to start. Follow it in the log above.

**If you set `AutoDeploy=false`**, the stack installed the toolchain and cloned
this repository but ran nothing. One command does the rest:

```bash
cd /opt/infra/sample-e2b-on-aws
sudo bash deploy-all.sh
```

It runs the same steps, in the same order, that `AutoDeploy=true` would:
`init` → `packer` → `terraform` → `init-db` → `build` → `prepare` → `deploy` →
`create-template`. Each step that succeeds writes `/opt/.e2b-step-<name>.done`,
so if one fails you can fix the cause and re-run the script — it resumes at the
step that broke instead of repeating the work before it.

```bash
sudo bash deploy-all.sh --list             # steps, and which are already done
sudo bash deploy-all.sh --skip-template    # stop after deploy, no test template
sudo bash deploy-all.sh --only terraform   # re-run one step, ignoring its marker
sudo bash deploy-all.sh --force            # clear all markers and start over
sudo bash deploy-all.sh --help
```

> **Note:** the full chain took about 45 minutes on an `x86_64` `dev` stack.
> `build` (compiling and pushing the service images, ~19 min) and `packer`
> (the AMI, ~14 min) dominate; everything else is minutes.

### Step 5 — Configure DNS Records (Cloudflare)

1. **Wildcard DNS**: Add a `*` CNAME record pointing to the Application Load Balancer (ALB) DNS name
2. **Nomad Dashboard**: Navigate to `https://nomad.<your-domain>`
3. **Retrieve Token**: Run `cat /opt/config.properties` to get the Nomad management token

<details>
<summary><strong>📊 Logging & Monitoring (Optional)</strong></summary>

The logging and monitoring stack consists of three components. The deploy step of
`deploy-all.sh` deploys Loki and the logs collector on every stack, and the OTel
collector once you have configured a backend for it (see below):

| Component | Type | Purpose | Port |
|---|---|---|---|
| **OTel Collector** | system (all nodes) | Collects metrics, traces, and application logs via OTLP | 4317 (gRPC), 4318 (HTTP) |
| **Logs Collector (Vector)** | system (all nodes) | Collects sandbox user logs, routes to Loki | 30006 |
| **Loki** | service (api node) | Log storage and query engine, backed by S3 | 3100 |

**Architecture:**

```
┌─────────────────────────────┐     ┌──────────────────────┐
│ Go Services (api/orch/proxy)│     │ Sandbox envd         │
│  OTel SDK → gRPC :4317      │     │  HTTP → :30006       │
└──────────┬──────────────────┘     └──────────┬───────────┘
           │                                    │
           ▼                                    ▼
┌──────────────────────┐            ┌──────────────────────┐
│   OTel Collector      │            │   Vector (logs-coll) │
│   Metrics/Traces/Logs │            │   Sandbox user logs  │
│   → Customer endpoint │            │   → Loki             │
└──────────────────────┘            └──────────┬───────────┘
                                               ▼
                                    ┌──────────────────────┐
                                    │   Loki               │
                                    │   Storage: S3 bucket │
                                    └──────────────────────┘
```

#### Deploy the logging module

Sandbox user logs are the one part of this stack that needs no external backend:
Vector ships them to a Loki that runs in the cluster and stores in S3. The deploy
step does this on its own; to redeploy the two jobs by hand, Loki first because
Vector's sink resolves `loki.service.consul`:

```bash
source nomad/nomad.sh          # exports NOMAD_ADDR / NOMAD_TOKEN
bash nomad/deploy.sh loki
bash nomad/deploy.sh logs-collector
```

`logs-collector` is a `system` job, so it lands one allocation per node — the api,
build and sandbox nodes all ship logs. Storage is the Loki bucket CloudFormation
created, `{stack-name}-loki-{account-id}`; retention is Loki's default, not S3
lifecycle, so set a lifecycle rule on that bucket if the volume matters to you.

**Deploy this even if you have no OTel backend.** Without `logs-collector` the
services keep POSTing to `localhost:30006`, nothing is listening, and the log line
is dropped — which is how a template build failure once surfaced only as
`Build failed: An internal error occurred` with the real cause
(`stat /fc-versions/...: no such file or directory`) discarded.

#### Query the logs

Loki has no UI of its own. It listens on the private address of the node its
allocation landed on, so find that node and query the HTTP API from the bastion:

```bash
source nomad/nomad.sh
ALLOC=$(nomad job status loki | sed -n '/^Allocations/,$p' | awk 'NR==3{print $1}')
NODE=$(nomad alloc status -json "$ALLOC" | jq -r .NodeID)
LOKI=$(nomad node status -json "$NODE" | jq -r .HTTPAddr | cut -d: -f1)

# What labels exist yet
curl -s "http://$LOKI:3100/loki/api/v1/labels" | jq -c .data
# ["buildID","category","envID","sandboxID","service","source","teamID"]

# Everything one sandbox emitted in the last 10 minutes
curl -s --get "http://$LOKI:3100/loki/api/v1/query_range" \
  --data-urlencode 'query={sandboxID="<sandbox-id>"}' \
  --data-urlencode "start=$(( $(date +%s) - 600 ))000000000" \
  --data-urlencode 'limit=50' | jq -r '.data.result[]?.values[]?[1]'
```

Each line is a JSON object carrying the command, pid, exit status, `teamID` and
`envID`, so `{service="envd"}` gives every sandbox's activity and
`{sandboxID="..."}` narrows it to one. An empty label list means no logs have
arrived yet — either `logs-collector` is not deployed or no sandbox has run.

> Consul DNS is not resolvable from the bastion, which is why the address is
> looked up through Nomad rather than by using `loki.service.consul` directly.
> Inside the cluster that name works, and it is what Vector and the API use.

#### Deploy with Customer OTel Endpoint

Point the cluster at your own OTLP/HTTP backend — Grafana Cloud, Datadog,
Honeycomb, New Relic, or a collector you run. Do it once the regular installation
has finished: add the backend to `/opt/config.properties` on the bastion, then
let `deploy-all.sh` render and deploy the collector.

```bash
cd /opt/infra/sample-e2b-on-aws

# 1. The backend. otel_customer_endpoint is the OTLP/HTTP base URL - the exporter
#    appends /v1/metrics, /v1/traces and /v1/logs itself, so leave those out.
cat << EOF | sudo tee -a /opt/config.properties
otel_customer_endpoint=https://otlp-gateway-prod-us-east-0.grafana.net/otlp
otel_customer_header_name=Authorization
otel_customer_header_value=Basic <base64(instanceID:token)>
EOF

# 2. Render the jobs with it, then deploy
sudo bash deploy-all.sh --only prepare
sudo bash deploy-all.sh --only deploy
```

| Backend | `otel_customer_header_name` | `otel_customer_header_value` |
|---|---|---|
| Grafana Cloud | `Authorization` | `Basic <base64(instanceID:token)>` |
| Datadog | `DD-API-KEY` | your API key |
| Honeycomb | `x-honeycomb-team` | your ingest key |
| New Relic | `api-key` | your licence key |
| Self-hosted, no auth | *(leave both out)* | |

The deploy step checks the settings before it deploys the collector (Loki and the
logs collector go first either way) and fails with a message instead of shipping
a collector that cannot start or that sends somewhere else:

- With a header the endpoint must be `https://` — the credential is not sent in
  clear. Set `otel_customer_header_name` and `otel_customer_header_value`
  together, or neither.
- The endpoint and the header value may not contain quotes, backslashes, `$`,
  backticks, braces, control characters or double spaces: they are substituted
  verbatim into the collector's YAML, which also expands `${...}` itself. API keys
  and `Basic`/`Bearer` tokens never need them. Header names are letters, digits,
  `-` and `_`.
- If an `otel_customer_*` key changed after the last prepare, deploy refuses to
  run with the stale rendered job and tells you to rerun prepare first.
- The collector is a `system` job that `nomad job run` does not wait for, so the
  step waits until it is running on every node without restarts. That proves the
  collector is up, not that the backend accepts what it sends: a wrong credential
  shows up as `Exporting failed` in `nomad alloc logs -stderr <alloc-id>`.

To change the backend, append the new keys (the last occurrence of a key wins)
and run the same two commands. To drop the header, append both header keys empty. To turn the collector off,
append `otel_customer_endpoint=` and run them again: the deploy step stops the running
collector, so it does not keep sending to the old backend with the old
credential. Without an `otel_customer_endpoint` the deploy step simply leaves the
collector out, which is what a fresh installation does.

> The keys live in `/opt/config.properties`, like the other credentials there, and
> are lost if the init step is rerun: init regenerates the file from the stack
> outputs. Add them again afterwards.

> **No backend yet?** Sandbox user logs do not need one: `logs-collector` writes
> them to the in-cluster Loki, and the deploy step runs it on every stack. Only the
> OTel pipeline (metrics, traces, service logs) requires an endpoint to send to.

#### Data Flow Details

| Data Type | Source | Pipeline | Storage |
|---|---|---|---|
| **Metrics** (application) | Go services OTel SDK | → OTel Collector → Customer endpoint | External |
| **Metrics** (infrastructure) | Nomad `/v1/metrics` | → OTel Collector (Prometheus scrape) → Customer endpoint | External |
| **Traces** | Go services OTel SDK | → OTel Collector → Customer endpoint | External |
| **Application Logs** | Go services zap logger | → OTel Collector (OTLP log bridge) → Customer endpoint | External |
| **Sandbox User Logs** | envd → orchestrator | → Vector (:30006) → Loki (:3100) | **S3** (Loki bucket) |

> **Note:** Every metric, trace and log the OTel collector exports carries the EC2
> host and zone it came from (`host.id` is the instance ID, plus `host.name`,
> `host.type`, `cloud.availability_zone`, ...), read from the instance metadata
> service. The node identity each service reports for itself is kept as
> `nomad.node.id`: the Nomad node ID for api, client-proxy and orchestrator, the
> Nomad node name (which is the instance ID) for template-manager. Nomad's own
> metrics and the collector's self-metrics have no `nomad.node.id`.

> **Note:** Sandbox user logs always go through Vector → Loki → S3, independent of the OTel pipeline. The Loki S3 bucket is created by CloudFormation (`{stack-name}-loki-{account-id}`); Terraform only grants the nodes access to it.

</details>

### Step 6 — Test E2B

**Create a template:**

```bash
# On the bastion, from the repository root (/opt/infra/sample-e2b-on-aws):
# the script reads /opt/config.properties, which only exists there.

# Create from e2bdev/code-interpreter (default on x86_64). That image is published
# for linux/amd64 only, so arm64 (Graviton) stacks default to e2bdev/base instead,
# with no start command (no Jupyter).
bash tools/legacy/create_template.sh

# Create from a Dockerfile
bash tools/legacy/create_template.sh --docker-file <Docker_File_Path>

# Example: Desktop
bash tools/legacy/create_template.sh --docker-file test_use_case/Dockerfile/e2b.Dockerfile.Desktop

# Example: BrowserUse
bash tools/legacy/create_template.sh --docker-file test_use_case/Dockerfile/e2b.Dockerfile.BrowserUse

# Example: S3FS
bash tools/legacy/create_template.sh --docker-file test_use_case/Dockerfile/e2b.Dockerfile.s3fs

# Example: Code Interpreter (customized)
bash tools/legacy/create_template.sh --docker-file test_use_case/Dockerfile/e2b.Dockerfile.code_interpreter

# Create from an ECR image in your own account
bash tools/legacy/create_template.sh --ecr-image <ECR_IMAGE_URI>
```

**Create a sandbox:**

```bash
# e2b_API:     jq -r .teamApiKey infra-iac/db/config.json   (on the bastion, from the repo root)
# template_ID: e2b template list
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

## 🔄 Deployment (Existing VPC)

If you already have a VPC with subnets configured, use the `e2b-setup-env-existing-vpc.yml` template instead.

### Step 1 — Deploy CloudFormation Stack

1. Open AWS CloudFormation console and create a new stack
2. Upload the `e2b-setup-env-existing-vpc.yml` file (with the AWS CLI, see [Template size](#template-size))
3. Configure the following parameters:

| Parameter | Description |
|---|---|
| **Stack Name** | Lowercase, at most 19 characters and containing `e2b` (e.g., `e2b-infra`), see [Stack name](#stack-name) |
| `ExistingVpcId` | Your existing VPC ID |
| `ExistingPrivateSubnet1Id`, `ExistingPrivateSubnet2Id`, `ExistingPrivateSubnet3Id` | Private subnet IDs, one in each of three AZs |
| `ExistingPublicSubnet1Id`, `ExistingPublicSubnet2Id`, `ExistingPublicSubnet3Id` | Public subnet IDs, one in each of the same three AZs |
| `PublicAccess` | `public` (default) or `private`, in lowercase (the new-VPC template capitalizes them); `private` makes the load balancer internal, in the private subnets |
| `ClientSubnetType` | `Private` (default) or `Public`; `Public` uses the three public subnets above, which must route `0.0.0.0/0` to an internet gateway |
| `AllowRemoteSSHIPs` | CIDR allowed to SSH to the bastion, which runs in `ExistingPrivateSubnet1Id`. Defaults to `10.0.0.0/8`; set your own range if your VPC or admin network is outside it |
| `Environment` | `prod` (default) or `dev`. `prod` turns on deletion protection for the load balancer and the Aurora cluster, and runs the Nomad server and API nodes on `m7i.4xlarge` instead of `t3.xlarge` (arm64: `m7g.4xlarge` instead of `t4g.xlarge`) |
| `BaseDomain` | A domain you own, different for every deployment: `*.<BaseDomain>` can point at only one load balancer |
| `DBUsername` | No default; you have to set it |
| `DBPassword` | 8-30 characters, letters and digits only, with at least one of each |
| `Architecture`, `KeyName` | Same as standard deployment |

4. The template automatically discovers your VPC CIDR block via a Lambda function

#### Template size

The template is over the 51,200 bytes CloudFormation accepts as an inline template body (`--template-body`). The console's **Upload a template file** works anyway, because the console stores the file in S3 and passes its URL. With the AWS CLI, upload it to S3 yourself and pass `--template-url`:

```bash
aws s3 cp e2b-setup-env-existing-vpc.yml s3://<bucket>/
aws cloudformation create-stack --stack-name <stack-name> --capabilities CAPABILITY_IAM \
  --template-url https://<bucket>.s3.<region>.amazonaws.com/e2b-setup-env-existing-vpc.yml \
  --parameters file://<parameters>.json
```

#### Stack name

The stack name goes into resource names and permissions, so it has to be:

- **Lowercase**: it is part of the S3 bucket names.
- **At most 19 characters**: the target groups are named `<stack-name>-client-proxy` and `<stack-name>-nomad-server`, and a target group name is limited to 32 characters.
- **Containing `e2b`**: the bastion's role may only create IAM roles, instance profiles, policies and secrets whose names contain `e2b`, and terraform names them `<stack-name>-...`.
- **Not another stack's name plus a `-` suffix**, such as `e2b-prod-2` next to `e2b-prod`: permissions scoped to `<stack-name>-*`, like the bastion's Run Command access to the cluster nodes and the nodes' permission to terminate Auto Scaling instances, would reach the other stack too.

### Step 2 — Post-Deployment

Domain validation, bastion access, DNS setup, monitoring, and testing follow the same process as the [standard deployment](#step-2--validate-domain-certificate) starting from Step 2. Two of the DNS records have a deadline:

- Add the ACM validation CNAME ([Step 2](#step-2--validate-domain-certificate)) while the stack is still creating. Until the certificate is validated the stack stays in `CREATE_IN_PROGRESS`, and the deploy chain waits for the stack to complete.
- Point `*.<BaseDomain>` at the load balancer ([Step 5](#step-5--configure-dns-records-cloudflare); the stack outputs its DNS name as `CFNALBDNS`) before the chain reaches `create-template`, which waits five minutes for `https://api.<BaseDomain>/health` and then fails.

If your DNS provider proxies traffic (for example Cloudflare), set these records to DNS-only.

> **Note:** The existing VPC template uses Aurora Serverless PostgreSQL and Redis Serverless.

#### A second stack in the same account

Give it its own `BaseDomain` and a stack name that does not overlap (see [Stack name](#stack-name)).

**ECR images are shared.** The `e2b-core/api`, `e2b-core/db-migrator` and `e2b-core/client-proxy` repositories exist once per account, not per stack. Every deployment's `build` step pushes them as `:latest`, and every stack pulls `:latest` each time those jobs start, so both stacks run whichever build was pushed last. Keep them on the same code.

**Teardown order.** If one stack runs in the other's VPC, tear it down first. Deleting the VPC's own stack first removes its NAT gateway and route tables while the other stack still uses them, and then fails on the subnets that are still in use. On each stack's bastion, run `sudo bash infra-iac/destroy.sh` from the repository root, adding `--keep-artifacts` on every stack except the last in the account. Without the flag, `destroy.sh` deletes those repositories and `e2bdev/base`, which the other stack still uses; with it, ECR repositories and S3 objects are left in place.

---

## 🖥️ Using E2B CLI

```bash
# Installation Guide: https://e2b.dev/docs/cli
# Pin the version this deployment was verified with (see the table below).
# brew cannot pin a version, so it is not used here.
npm i -g @e2b/cli@2.16.1          # or run each command as: npx -y @e2b/cli@2.16.1 <command>

# Export environment variables
# (query teamApiKey from /opt/config.properties)
#
# E2B_ACCESS_TOKEN is not set here: upstream dropped the access_tokens table, so
# this deployment no longer issues an sk_e2b_ token. CLI commands that take a
# team API key work; the ones that authenticate as a user need an auth provider,
# which this deployment does not run.
export E2B_API_KEY=xxx
export E2B_DOMAIN="<e2bdomain>"

# Common commands
e2b template list                 # List templates - the template ID the SDK needs
e2b sandbox list                  # List all sandboxes
e2b sandbox connect <sandbox-id>  # Connect to a sandbox
e2b sandbox kill <sandbox-id>     # Kill a sandbox
e2b sandbox kill --all            # Kill all sandboxes
```

### Client versions this deployment was verified with

| Client | Version | Install |
|---|---|---|
| E2B CLI | `2.16.1` | `npm i -g @e2b/cli@2.16.1` |
| Python SDK `e2b` | `2.46.0` | `pip install e2b==2.46.0 e2b-code-interpreter==2.9.2` |
| Python SDK `e2b-code-interpreter` | `2.9.2` | same command - pin both, or the dependency floats to the newest `e2b` |
| `envd` (in-sandbox agent, server side) | `0.7.0` | built by the deploy chain, not installed by you |

Verified against the code layer at upstream `225f963`. `envd` is reported by the
API on every create (`envdVersion`) and by `e2b sandbox list`, so it is the
quickest way to confirm which build a sandbox actually came from.

Only `E2B_API_KEY` and `E2B_DOMAIN` are needed — `e2b sandbox list` and
`e2b template list` were both checked with no `E2B_ACCESS_TOKEN` set, which is
what this deployment can offer now that upstream dropped user access tokens.
If `~/.e2b/config.json` holds an older E2B Cloud login, every command first
prints "Your CLI authentication config is deprecated. You have been signed out."
That is harmless here: the CLI leaves the file alone and uses the two variables.

Two scripts in `tools/` exercise the API against a running deployment:

```bash
python3 tools/api-smoke-test.py                  # auth, templates, sandbox lifecycle
python3 tools/api-load-test.py --sandboxes 40    # concurrency: burst, fan-out, churn
# add --replicas <ip:port>,<ip:port> to also assert the API replicas share state
```

Both read the credentials the deploy chain wrote, so there is nothing to export
first, and both clean up every sandbox they create.

---

## 🐍 Using the Python SDK

Run this from any machine that resolves `*.<e2bdomain>`. It pins the SDK versions
from the table above and goes through a sandbox's lifecycle: create, run a
command, reach the internet, write a file, list, pause and resume, then run code
through `e2b-code-interpreter`. `uv` keeps it out of your environments; with pip,
install `e2b==2.46.0 e2b-code-interpreter==2.9.2` and run the same script.

```bash
export E2B_API_KEY=xxx               # teamApiKey from /opt/config.properties
export E2B_DOMAIN="<e2bdomain>"      # without it the SDK talks to E2B Cloud (api.e2b.app)
export E2B_TEMPLATE=<template_ID>    # from `e2b template list`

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

A working deployment prints `egress: 200`, `listed: True`, `after resume: hi` and
`run_code: 42`.

Two things differ from E2B Cloud. Both apply to the
[e2b-cookbook](https://github.com/e2b-dev/e2b-cookbook) examples as well:
`hello-world-python`, for one, has only `E2B_API_KEY` in its `.env.template` and
calls `Sandbox.create()` with no template.

- **Set `E2B_DOMAIN`.** Without it every call goes to `api.e2b.app`, where this
  deployment's key is not valid.
- **Pass `template=`.** Without it `e2b_code_interpreter` asks for its default
  template `code-interpreter-v1`, which this deployment does not have, and the
  create fails with a 404. The template the deploy chain builds (alias
  `test-<timestamp>`) comes from `e2bdev/code-interpreter`, so it serves both
  `e2b.Sandbox` and `e2b_code_interpreter.Sandbox`. On an arm64 stack it comes
  from `e2bdev/base`, which has no Jupyter, so only `e2b.Sandbox` works there.

---

## 🗑️ Snapshot Retention

Pausing a sandbox writes a snapshot into the templates bucket, next to the
template builds it was layered on, and nothing upstream ever deletes it — not
even `DELETE /sandboxes/{id}`, which only hides the database row. The
`snapshot-retention` Nomad job (`nomad/origin/snapshot-retention.hcl`, built
from `tools/snapshot-retention`) runs daily at 03:00 UTC and applies one policy:

- A paused sandbox whose **last pause is older than 90 days** is soft-deleted:
  it disappears from `e2b sandbox list` and cannot be resumed, exactly as if it
  had been deleted through the API.
- **7 days later** its objects are deleted from the bucket and its build rows
  from the database — but only after the job has confirmed, from the headers of
  every live template and snapshot, that nothing still reads those blocks. A
  fork's checkpoint, a snapshot template, or a template built from one keeps its
  ancestors alive. Template objects are never touched.
- Snapshots deleted through the API follow the same 90-day / 7-day rule.

Why a job rather than an S3 lifecycle rule: snapshots are diffs. A newer
snapshot's header points at blocks of older snapshots and of the template, and a
running sandbox reads them lazily. Expiring objects by age would corrupt them.

The job ships as a **dry run**: it logs every `MARK` and `PURGE` it would make
and changes nothing. Review a run, then enable it:

```bash
# Trigger a run now and read its log
nomad job periodic force snapshot-retention
nomad job status snapshot-retention        # child job -> allocation id
nomad alloc logs <alloc-id>

# Enable deletion
echo "RETENTION_APPLY=true" >> /opt/config.properties
bash nomad/prepare.sh
bash nomad/deploy.sh snapshot-retention
```

Only one run executes at a time: a manual run started while the nightly one is
active exits at once with `another snapshot-retention run holds the lock`.

Within the 7-day window a marked sandbox can be brought back by clearing the
soft delete on its snapshot env (the `env` in the `MARK` log line). The extra
conditions keep a mistyped id from resurrecting a template someone deleted on
purpose:

```sql
UPDATE envs SET deleted_at = NULL
WHERE id = '<env-id>' AND source = 'snapshot' AND deleted_at IS NOT NULL;
```

The same statement covers the one edge case the job does not handle itself: a
sandbox that was running at the moment it was marked stays hidden after its
next pause. Its objects are safe — that pause keeps them for another 90 days —
it just needs the soft delete cleared to show up again. These envs are the ones
that gained a build after they were soft-deleted, so they can be listed without
the log:

```sql
SELECT e.id, s.sandbox_id, e.deleted_at
FROM envs e JOIN snapshots s ON s.env_id = e.id
WHERE e.source = 'snapshot' AND e.deleted_at IS NOT NULL
  AND EXISTS (SELECT 1 FROM env_build_assignments a JOIN env_builds b ON b.id = a.build_id
              WHERE a.env_id = e.id AND GREATEST(b.created_at, a.created_at) > e.deleted_at);
```

`RETENTION_DAYS` and `PURGE_DELAY_DAYS` live in the job spec. The delay must
exceed the longest sandbox lifetime (`tiers.max_length_hours`); the job refuses
to run otherwise.

The tool is compiled against the vendored code layer and pinned to the newest
database migration it was verified with (`verifiedMigration` in
`tools/snapshot-retention/schema.go`). After an upstream sync that adds
migrations, `go test` for the tool fails until the constant is bumped, and a
deployed binary that meets a newer schema runs as a dry run and exits non-zero.
Treat a failing build or test of `tools/snapshot-retention` as a failed sync.

---

## 🔧 Troubleshooting

<details>
<summary><strong>No nodes were eligible for evaluation</strong></summary>

Check node status and constraints in the Nomad dashboard.

</details>

<details>
<summary><strong>Driver Failure: Failed to pull from ECR</strong></summary>

**Error:** `pull access denied ... Your authorization token has expired`

**Solution:** Execute `aws ecr get-login-password --region us-east-1` to get a new ECR token and update the HCL file.

</details>

For other unresolved issues, contact support.

---

## 🧹 Resource Cleanup

Two scripts tear a deployment down, in this order. Run both on its bastion
([Step 3](#step-3--connect-to-bastion-machine)), from the repository root:

```bash
cd /opt/infra/sample-e2b-on-aws
sudo bash infra-iac/destroy.sh       # first: what the deploy chain created
sudo bash infra-iac/destroy-cnf.sh   # then: the CloudFormation stack
```

Each prints the stack, region and buckets it works on, then asks you to type the
stack name to continue: `--yes` skips the prompt, `--dry-run` only prints what
would be deleted, `--help` lists the options. Both exit non-zero if a step failed,
and re-running them is safe. For two stacks in one account or one VPC, follow
[A second stack in the same account](#a-second-stack-in-the-same-account) for
which goes first and where `--keep-artifacts` is needed.

**1. `destroy.sh`** removes what the deploy chain created, newest first:

- stops and purges the Nomad jobs;
- deletes the build artifacts: this deployment's template repositories
  (`e2bdev/base/<templateID>`, IDs read from its database), `e2bdev/base`, the
  `e2b-core/api`, `e2b-core/db-migrator` and `e2b-core/client-proxy` repositories,
  the objects in the templates and build-cache buckets and the `fc-*` prefixes in
  the E2B bucket. `--keep-artifacts` skips this and leaves the ECR repositories
  and S3 objects in place (`destroy-cnf.sh` still empties the stack's buckets);
- turns off the load balancer's deletion protection and runs `terraform destroy`:
  the cluster's Auto Scaling groups, launch templates, security groups, IAM role
  and secrets;
- purges the `<stack-name>-*` secrets the destroy only scheduled for deletion, so
  a redeploy can reuse their names;
- on the bastion, deletes the generated files and step checkpoints, and keeps
  `/opt/config.properties` minus the sections later steps appended to it.

It keeps the orchestrator AMI (`<stack-name>-orch-*`) on purpose and prints the
commands that deregister it and delete its snapshots, and it leaves the
CloudFormation stack alone.

**2. `destroy-cnf.sh`** empties the stack's four S3 buckets and deletes the stack
with everything it owns: the load balancer, Aurora, ElastiCache, the buckets, the
bastion and its IAM role, and on a new-VPC stack the VPC and its NAT gateway. It
refuses to start while the Terraform state, which lives in the E2B bucket, still
tracks resources (`--force` goes ahead and orphans them), so run `destroy.sh`
first. On a `prod` stack, turn off the Aurora cluster's deletion protection in the
RDS console before running it: `prod` turns it on and neither script turns it off.

The deletion is asynchronous and takes the bastion with it, which ends your
session; follow it in the CloudFormation console. If the stack ends in
`DELETE_FAILED`, the usual cause is a bucket that received new objects after the
emptying pass: empty it and delete the stack again.

**3. Manual Verification**

Once the stack is gone, check what stays on purpose:

| Service | Check |
|---|---|
| EC2 | The `<stack-name>-orch-*` AMI and its snapshots: unless you redeploy, deregister and delete them with the commands `destroy.sh` printed |
| ECR | After `--keep-artifacts`: the repositories it left in place |

---

## 🔐 Security

See [CONTRIBUTING](CONTRIBUTING.md#security-issue-notifications) for more information.

## 📄 License

This project is licensed under the [Apache-2.0 License](LICENSE).
