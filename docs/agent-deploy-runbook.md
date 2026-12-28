# Agent deployment runbook

A runbook for an AI agent that deploys, upgrades and tears down this stack end to end with the AWS
CLI: each step is a command plus the check that proves it worked, and [README.md](../README.md) has
the reasons. The stack targets the AWS commercial regions (the `aws` partition): the templates and
terraform use `arn:aws:` ARNs, and the chain uses ECR at `<account-id>.dkr.ecr.<region>.amazonaws.com`
(`tools/build-and-upload.sh`). Placeholders: `<stack-name>`, `<region>`, `<account-id>`,
`<base-domain>`, `<template-bucket>` (an S3 bucket in `<region>` the human names for the template
file), `<e2b-bucket>` (stack output `CFNE2BBUCKET`), `$BASTION` (bastion instance ID, §4 step 4).

## 1. Ground rules

1. **Never print a secret**: not in a command line, its output, a file you show, or your report.

| Secret | Where |
|---|---|
| `DBUsername`, `DBPassword` | your parameters file (§4), NoEcho in the stack; the DB credentials also in Secrets Manager `e2b-<stack-name>-db-credential`; `DBUsername` also in plain text in the `CFNDBURL` output and its export, which `init` copies into `/opt/config.properties` |
| Nomad and Consul tokens, gossip key, `api_secret`, `admin_token`, `volume_token_key` | `/opt/config.properties` below `# Terraform outputs added on`; Secrets Manager `<stack-name>-*`; the terraform state |
| Team API key (`e2b_` and 40 hex digits) | `infra-iac/db/config.json`, key `teamApiKey`; `/opt/config.properties` under `# E2B配置` (from `init-db`; gone after the next `terraform`) |
| DB URL with password, tokens | `nomad/deploy/*-deploy.hcl`, `/tmp/nomad_env.sh`, `nomad job inspect` |
| Several of the above | `/tmp/e2b.log`, `/var/log/cloud-init-output.log`: terraform plan and apply print the `[id=...]` of the ACL tokens and gossip key; stacks from older revisions also logged the DB password, the team API key and, from `prepare.sh` and `start.sh`, config values |

2. **Pipe everything you read on the bastion through `redact`**, defined at the top of each script
   you run there. It drops terraform resource and plan lines (never return those: `random_uuid` and
   `random_id` in `infra-iac/terraform/main.tf` are the ACL tokens and gossip key, and terraform
   prints their `[id=...]` and values), then masks values whose key contains pass, secret, token or
   key, URL credentials, GitHub tokens, team API keys and UUIDs (the ACL tokens are UUIDs). It is a
   net, not a licence: read only the lines you need, never a whole file.

```bash
redact() {
  grep -avE '\[id=|: (Creating|Reading|Refreshing state|Modifying|Destroying)\.\.\.|(Creation|Read|Modifications|Destruction) complete|Still (creating|reading|modifying|destroying)|^[[:space:]]*([-+~]|-/\+|<=)[[:space:]]|^[[:space:]]*# [A-Za-z0-9_.]+(\[[^]]*\])? (will|must|has) ' |
  sed -E \
    -e 's/^([[:space:]]*(export[[:space:]]+)?[A-Za-z0-9_.-]*([Pp][Aa][Ss][Ss]|[Ss][Ee][Cc][Rr][Ee][Tt]|[Tt][Oo][Kk][Ee][Nn]|[Kk][Ee][Yy])[A-Za-z0-9_.-]*[[:space:]]*[=:]).*/\1[REDACTED]/' \
    -e 's/("[A-Za-z0-9_.-]*([Pp][Aa][Ss][Ss]|[Ss][Ee][Cc][Rr][Ee][Tt]|[Tt][Oo][Kk][Ee][Nn]|[Kk][Ee][Yy])[A-Za-z0-9_.-]*"[[:space:]]*:[[:space:]]*)"[^"]*"/\1"[REDACTED]"/g' \
    -e 's#://[^/@[:space:]]+@#://[REDACTED]@#g' \
    -e 's/(gh[opsu]_|github_pat_)[A-Za-z0-9_]+/[REDACTED]/g' \
    -e 's/e2b_[0-9a-fA-F]{20,}/e2b_[REDACTED]/g' \
    -e 's/[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}/[UUID]/g'
}
```

3. **Stop at every GATE** until the human answers. Among them: inputs and cost (§3), the ACM record
   (§4), the wildcard record (§5.4), the upgrade (§5.5), the team API key leaving the bastion (§6),
   and all of teardown (§8).
4. **Delete only what this stack created**: never another stack's resources, buckets passed in as
   `Existing*BucketName`, DNS records, or anything you found but did not create.
5. **Assume production.** `Environment` defaults to `prod`; keep to read-only calls on every stack
   you did not create in this session unless the human directs otherwise.
6. **Poll, don't block.** Stack creation, the chain (about 45 minutes on x86_64 `dev`,
   [README Step 4](../README.md#step-4--run-the-deployment-or-watch-it-run)) and teardown run long:
   start them detached and check every few minutes with a short call.
7. **Don't weaken security.** Use SSM, not SSH; never open port 22 to `0.0.0.0/0`, whatever the
   `AllowRemoteSSHIPs` description says; never turn off a protection without the human's approval.

## 2. Inputs

Ask the human for every value without a default; leave the rest at their defaults unless asked.

| Parameter | Choose | Check |
|---|---|---|
| stack name | lowercase, starts with a letter, at most 19 characters, contains `e2b`; not another stack's name plus `-...`, and no other stack is this name plus `-...` ([why](../README.md#stack-name)) | `[[ $S =~ ^[a-z][a-z0-9-]{0,18}$ && $S == *e2b* ]]`; §3 step 4 |
| `BaseDomain` | a domain the human controls, one per deployment | `^([a-zA-Z0-9-]+\.)+[a-zA-Z]{2,}$`; GATE |
| `Architecture` | `x86_64` or `arm64` (no default) | |
| `Environment` | `prod` (default: larger server and API nodes, ALB and Aurora deletion protection) or `dev` | |
| `ClientInstanceType` | empty means `r8i.24xlarge` (x86_64) or `c8g.metal-48xl` (arm64); else a type of that architecture, bare metal or with nested virtualization. A CPU other than the build nodes' (`m8i.4xlarge`, `c8g.metal-24xl`) needs `build_on_client = true` in `infra-iac/terraform/main.tf` before the terraform step, or templates fail with 503 ([CPU caveat](../README.md#client-cpu-and-where-templates-are-built)). A stack from an older template may hold `c5.metal` or `c7g.metal` as `CFNCLIENTINSTANCETYPE`: fix it before the next terraform step | §3 step 3 |
| `ClientSubnetType` | `Private` (default, NAT egress) or `Public` ([placement](../README.md#client-node-placement)) | |
| `PublicAccess` | new VPC: `Public` or `Private`; existing VPC: `public` or `private`, lowercase | exact case |
| `KeyName` | an existing EC2 key pair, required even though you use SSM | `aws ec2 describe-key-pairs --key-names <name>` |
| `DBUsername` | 1-16 letters and digits, starting with a letter, not a reserved word (the strictest rule in the AWS docs, which disagree on length and underscores); the templates do not check it, so a bad name fails the stack at `AuroraCluster` at the latest | `[[ $U =~ ^[A-Za-z][A-Za-z0-9]{0,15}$ ]]` |
| `DBPassword` | 8-30 letters and digits, at least one of each; generate it (§4) | `[[ $P =~ ^[A-Za-z0-9]{8,30}$ && $P =~ [A-Za-z] && $P =~ [0-9] ]]` |
| `RepoBranch` | the branch `main` unless the human names another | §3 step 5 |
| `AutoDeploy` (new VPC) | `true` (default) runs the chain at boot; `false` waits for you, for example to set `build_on_client` before the terraform step | |
| `AvailabilityZone1`-`3` (new VPC) | three AZs that offer the client type | §3 step 3 |
| `ExistingVpcId`, `ExistingPrivateSubnet1Id`-`3Id`, `ExistingPublicSubnet1Id`-`3Id` (existing VPC) | all seven are required in every mode: three private and three public subnets in the same three AZs | §3 step 6 |

## 3. Preflight

**GATE** first: the human confirms the account, region, stack name, `Environment` and
`Architecture`, and accepts that the client nodes (96 or 192 vCPUs each by default) bill around the
clock. Then:

```bash
export AWS_DEFAULT_REGION=<region>
# 1. Identity. Check: an arn:aws: ARN of the account and role the human named.
aws sts get-caller-identity --query Arn --output text
# 2. Standard On-Demand vCPU quota. Check: at least the need below, else GATE (quota increase).
aws service-quotas get-service-quota --service-code ec2 --quota-code L-1216C47A --query Quota.Value
# 3. Client type. Check: all three AZs you will use are listed.
aws ec2 describe-instance-type-offerings --location-type availability-zone \
  --filters Name=instance-type,Values=<client-type> --query 'InstanceTypeOfferings[].Location' --output text
# 4. Neighbours. Check: no name clash (§2). If e2b-core/api exists, see below.
aws cloudformation list-stacks --query "StackSummaries[?StackStatus!='DELETE_COMPLETE'].StackName" --output text
aws ecr describe-repositories --repository-names e2b-core/api --query 'repositories[0].repositoryUri' --output text
# 5. Branch, in the public repository the bastion clones. Check: 200.
curl -s -o /dev/null -w '%{http_code}\n' \
  https://api.github.com/repos/aws-samples/sample-e2b-on-aws/branches/<RepoBranch>
# 6. Existing VPC only: subnets and their default routes. Check: see below.
aws ec2 describe-subnets --subnet-ids <six-subnet-ids> --query 'Subnets[].[SubnetId,VpcId,AvailabilityZone]' --output text
aws ec2 describe-route-tables --filters Name=association.subnet-id,Values=<subnet-id> \
  --query "RouteTables[].Routes[?DestinationCidrBlock=='0.0.0.0/0'][].[GatewayId,NatGatewayId]" --output text
# 7. Template, staged in S3: both are over the 51,200 bytes --template-body takes. Check: CAPABILITY_IAM.
T=e2b-setup-env.yml   # or e2b-setup-env-existing-vpc.yml
aws s3 cp "$T" "s3://<template-bucket>/<stack-name>/$T"
URL="https://<template-bucket>.s3.<region>.amazonaws.com/<stack-name>/$T"
aws cloudformation validate-template --template-url "$URL" --query Capabilities --output text
```

- Step 2: 3 server, 2 API, 1 client and 1 build node and the bastion need 136 vCPUs (x86_64 `dev`),
  196 (x86_64 `prod`), 312 (arm64 `dev`) or 372 (arm64 `prod`) with the default client type; the
  client group can grow to 5 nodes (`clusters` in `infra-iac/terraform/main.tf`), 384 vCPUs more on
  x86_64 and 768 on arm64.
- Step 4: an existing `e2b-core/api` means another deployment shares the `:latest` images
  ([README](../README.md#a-second-stack-in-the-same-account)): **GATE**, tell the human.
- Step 6: all six subnets in `ExistingVpcId`, private and public ones in the same three AZs; public
  ones route `0.0.0.0/0` to an `igw-`, private ones to a NAT gateway (the bastion runs in
  `ExistingPrivateSubnet1Id` and needs egress for its toolchain and SSM) unless the human confirms
  another path. No route table returned means the main one applies: query it with
  `--filters Name=vpc-id,Values=<vpc-id> Name=association.main,Values=true`.

## 4. Create the stack

1. Write the parameters file outside the repository without echoing a secret (`DB_USERNAME` from
   the human; add the other §2 parameters alike) and create the stack. Check:
   `jq -r '.[].ParameterKey' <file>` lists the keys, and `create-stack` prints an `arn:aws:` stack ID.

```bash
umask 077
until DB_PASSWORD=$(LC_ALL=C tr -dc 'A-Za-z0-9' </dev/urandom | head -c 24) &&
      [[ $DB_PASSWORD =~ [A-Za-z] && $DB_PASSWORD =~ [0-9] ]]; do :; done
jq -n --arg u "$DB_USERNAME" --arg p "$DB_PASSWORD" '[
  {ParameterKey: "DBUsername", ParameterValue: $u}, {ParameterKey: "DBPassword", ParameterValue: $p},
  {ParameterKey: "Architecture", ParameterValue: "x86_64"},
  {ParameterKey: "BaseDomain", ParameterValue: "<base-domain>"}, {ParameterKey: "KeyName", ParameterValue: "<key-name>"}
]' > ~/e2b-<stack-name>-params.json
aws cloudformation create-stack --stack-name <stack-name> --template-url "$URL" \
  --capabilities CAPABILITY_IAM --parameters file://$HOME/e2b-<stack-name>-params.json \
  --query StackId --output text
```

2. **GATE: ACM validation record.** The stack stays in `CREATE_IN_PROGRESS` until the
   `*.<base-domain>` certificate is validated. Once it exists, give the human the CNAME to add at
   the DNS provider (DNS-only if it proxies); several ARNs mean older pending certificates for the
   name, so ask which. Check: `dig +short CNAME <name>` prints the value, then the status reads `ISSUED`.
3. Poll every minute or two. Check: `CREATE_COMPLETE`. On `CREATE_FAILED` or `ROLLBACK_*` the oldest
   failure event is the cause; deleting the failed stack to retry the name is a **GATE**.
4. Read only the outputs you need (none carries a password, but `CFNDBURL` holds the DB user name),
   then delete the parameters file: the stack keeps the DB credentials in Secrets Manager.

```bash
# 2. ACM record, then its status
ARN=$(aws acm list-certificates --certificate-statuses PENDING_VALIDATION \
  --query "CertificateSummaryList[?DomainName=='*.<base-domain>'].CertificateArn" --output text)
aws acm describe-certificate --certificate-arn "$ARN" --output text \
  --query 'Certificate.[Status,DomainValidationOptions[0].ResourceRecord.[Name,Type,Value]]'
# 3. Stack status, and the failure reasons
aws cloudformation describe-stacks --stack-name <stack-name> --query 'Stacks[0].StackStatus' --output text
aws cloudformation describe-stack-events --stack-name <stack-name> \
  --query "StackEvents[?ResourceStatus=='CREATE_FAILED'].[LogicalResourceId,ResourceStatusReason]" --output text
# 4. Outputs and the bastion
aws cloudformation describe-stacks --stack-name <stack-name> --output text --query \
  "Stacks[0].Outputs[?OutputKey=='CFNALBDNS' || OutputKey=='CFNE2BBUCKET' || OutputKey=='CFNDOMAIN'].[OutputKey,OutputValue]"
BASTION=$(aws cloudformation describe-stack-resource --stack-name <stack-name> \
  --logical-resource-id BastionInstance --query StackResourceDetail.PhysicalResourceId --output text)
rm ~/e2b-<stack-name>-params.json
```

## 5. Run the deploy chain on the bastion

### 5.1 Reach the bastion through SSM

```bash
aws ssm describe-instance-information --filters "Key=InstanceIds,Values=$BASTION" \
  --query 'InstanceInformationList[0].PingStatus' --output text      # Check: Online
ssm_run() {  # ssm_run <local-script> [timeout-seconds]: prints the command ID
  local b64; b64=$(base64 < "$1" | tr -d '\n')
  aws ssm send-command --instance-ids "$BASTION" --document-name AWS-RunShellScript \
    --comment "agent: $(basename "$1")" --query Command.CommandId --output text \
    --parameters "$(jq -nc --arg b "$b64" --arg t "${2:-600}" \
      '{commands: ["f=$(mktemp)", "echo \($b) | base64 -d > \"$f\"", "bash \"$f\""], executionTimeout: [$t]}')"
}
ssm_get() {  # ssm_get <command-id>: status, exit code, stdout, stderr
  aws ssm get-command-invocation --instance-id "$BASTION" --command-id "$1" --output text \
    --query '[Status,ResponseCode,StandardOutputContent,StandardErrorContent]'
}
```

Scripts run as root: start each with `export HOME=/root` (as `deploy-all.sh` does) and `redact`.
`StandardOutputContent` keeps the first 24,000 characters and stays empty until the command ends, so
print a few lines, never whole files; on `InvocationDoesNotExist` right after sending, retry shortly.
`executionTimeout` defaults to 3600 seconds: start longer jobs with `systemd-run`, as below. The unit
runs outside the SSM agent's cgroup, outlives the SSM command (observed) and gets a clean environment.

### 5.2 Start and watch the chain

`deploy-all.sh` runs `init` → `packer` → `terraform` → `init-db` → `build` → `prepare` → `deploy` →
`create-template`, marks finished steps with `/opt/.e2b-step-<name>.done`, resumes at the first
unfinished one and logs to `/tmp/e2b.log`. The user data starts it on existing-VPC stacks and with
`AutoDeploy=true`; run `start-chain.sh` when `AutoDeploy=false` or to resume after a fix, and
`status.sh` every five minutes. The chain has no lock: `start-chain.sh` exits while `pgrep` finds a run,
the user data's included, and systemd refuses a second `e2b-chain` unit. Check: every step `[done]` and
`E2B Deploy Done!` in the log. On `Step <name> FAILED, aborting deploy chain`, read
`tail -n 60 /tmp/e2b.log | redact`, find the cause in §7, fix it and run `start-chain.sh` again.

```bash
# start-chain.sh, on the bastion; flags (§5.3) go after deploy-all.sh; >/dev/null keeps the log out of the journal
if pgrep -f 'deploy-all\.sh' >/dev/null; then echo "already running"; exit 0; fi
systemd-run --unit e2b-chain --collect bash -c \
  'export HOME=/root; cd /opt/infra/sample-e2b-on-aws && exec bash deploy-all.sh >/dev/null'
sleep 5; systemctl is-active e2b-chain   # Check: active

# status.sh, on the bastion (define redact first)
cd /opt/infra/sample-e2b-on-aws || exit 1
pgrep -f 'deploy-all\.sh' >/dev/null && echo "chain: running" || echo "chain: stopped"
bash deploy-all.sh --list
grep -aE 'Step [a-z-]+ (OK|FAILED)|E2B Deploy Done|Stack current state|RepoClone=' /tmp/e2b.log | tail -n 5 | redact
```

### 5.3 Re-run steps with care

- `--only <step>` runs one step and ignores its checkpoint, `--skip-template` stops before
  `create-template`, and `--stack-name <stack-name>` serves a log that lost its `StackName=` line.
- Every `terraform` run deletes `/opt/config.properties` from `# Terraform outputs added on` to the
  end and appends fresh values (`infra-iac/terraform/start.sh`), so lines below the marker are lost,
  `init-db`'s `teamId`/`teamApiKey` block too: read the key from `infra-iac/db/config.json`.
- `--only init` rewrites `/opt/config.properties` from the stack outputs alone: rerun `terraform` next.
- `--only init-db` and `--force` re-seed the database: the seeder deletes the team and its templates
  and issues a new team API key. **GATE** once anyone uses the stack.

### 5.4 GATE: wildcard DNS record

Before the chain reaches `create-template` (it waits five minutes for `https://api.<base-domain>/health`,
then fails), the human points `*.<base-domain>` (CNAME) at the `CFNALBDNS` output, DNS-only if the
provider proxies ([README Step 5](../README.md#step-5--configure-dns-records-cloudflare)). Check:
`dig +short CNAME api.<base-domain>` prints the ALB name; after `deploy`,
`curl -s -o /dev/null -w '%{http_code}\n' https://api.<base-domain>/health` prints `200` (run it on
the bastion when `PublicAccess` is private: the ALB is internal then).

### 5.5 Upgrade a running stack

**GATE**: the human names the stack, the target commit and the time. Restarting the orchestrator
ends the sandboxes on its node, so they pause the ones to keep; the API still lists the ended ones
as running until their timeout (observed). Another **GATE** before step 3: the diff touches
`e2b-setup-env*.yml` or `infra-iac/terraform/` (a stack update or a `terraform` run, not covered
here; the stability fixes need neither, see step 2), or adds files under `packages/db/migrations/`
(the api applies them when it starts, so take an Aurora snapshot first).

1. On the bastion, check out the target and list what changed. Check: `git log --oneline -1` shows
   the target, and the last command prints the files that trigger the GATE before step 3, or
   `no GATE paths` (`--stat` shortens long paths, observed).
2. Add the `/opt/config.properties` keys the target needs by hand (for the stability fixes,
   `max_guest_vcpus_per_node`: [incident-fixes](incident-fixes.md#deploy)). Don't run `terraform`
   for that: it issues a new admin token. Never run `init-db` or `--force` (§5.3).
3. Run `--only build`, then `--only prepare`, each with `start-chain.sh` (§5.2). Check:
   `Step build OK`, then `Step prepare OK`, each stamped after you started it: the log keeps the
   lines of earlier runs. `prepare` ends in about 3 seconds, so `start-chain.sh` prints `inactive`
   and SSM reports Failed; the log line decides (observed). `build` overwrites the
   `e2b-core/*:latest` images, which every stack in the account and region pulls at its next
   restart (§3 step 4).
4. Restart the api one allocation at a time, before the deploy. Its job file seldom changes, and
   while it doesn't, Nomad keeps the old image (observed). This takes about 2.5 minutes (observed).
5. Run `--only deploy` the same way. Check: a new `Step deploy OK`. A job whose rendered file
   changed restarts on its own.
6. Check: every running allocation of `api`, `client-proxy`, `orchestrator` and, where it runs,
   `template-manager` was created after `Step build OK` (`nomad job status -verbose <job>`; plain
   `status` shows only how long ago). Reschedule any that wasn't: a job whose file didn't change
   keeps the old image or binary (observed). For the stability fixes that's `client-proxy` (about
   10 seconds) and `template-manager` (about a minute), while the orchestrator's file changes and
   it restarts in step 5 (observed). Rescheduling the orchestrator prints a port collision and
   exits 1, but the new allocation still starts about 5 seconds later (observed). Then run §6
   steps 1 and 3.

```bash
# upgrade-checkout.sh, on the bastion (define redact first; put the target in place of <commit>)
cd /opt/infra/sample-e2b-on-aws || exit 1
OLD=$(sudo -u ubuntu git rev-parse HEAD)
sudo -u ubuntu git fetch -q origin && sudo -u ubuntu git checkout -q <commit> || exit 1
sudo -u ubuntu git log --oneline -1
sudo -u ubuntu git diff --stat "$OLD" HEAD | tail -n 40
sudo -u ubuntu git diff --name-only "$OLD" HEAD \
  | grep -E '^(e2b-setup-env|infra-iac/terraform/|packages/db/migrations/)' || echo "no GATE paths"

# restart.sh, on the bastion (define redact first): JOB=api for step 4, the job to reschedule for step 6
JOB=api
cd /opt/infra/sample-e2b-on-aws && source nomad/nomad.sh >/dev/null || exit 1
nomad job restart -reschedule -yes "$JOB" 2>&1 | tail -n 5 | redact
```

To roll back, run the same steps with the previous commit.

## 6. Acceptance

1. Health: `200`, as in §5.4.
2. Template: `create-template` logged `templateID: <id>` and `Building completed successfully!`.
   Build more on the bastion with `bash tools/legacy/create_template.sh` (`--docker-file <path>` or
   `--ecr-image <uri>`).
3. API lifecycle on the bastion (standard library only; it reads the key itself). Check: exit code 0
   and `N/N checks passed`, covering auth, templates, create, pause, resume, fork and delete:
   `cd /opt/infra/sample-e2b-on-aws && python3 tools/api-smoke-test.py 2>&1 | tail -n 40 | redact`.
4. SDK: run a command in a sandbox, pause it and resume it. Check: `run: ok` and `after resume: hi`.
   - Pin the [README versions](../README.md#client-versions-this-deployment-was-verified-with): the API
     serves `POST /sandboxes`, not `POST /v2/sandboxes` (`spec/openapi.yml`), and e2b 2.51.0 and
     later create through `/v2` and fail (observed). Set `E2B_DOMAIN`, pass `template=`
     ([README](../README.md#-using-the-python-sdk)), and give `commands.run(..., background=True)`
     `timeout=0` for long-lived processes: the default ends them after 60 seconds (observed).
   - The bastion has no pip: run the SDK in a container there, so the key stays on the bastion.
     The README script on your machine needs the key off the bastion: **GATE**.

```bash
# sdk-check.sh, on the bastion (define redact first)
cd /opt/infra/sample-e2b-on-aws || exit 1
export T=$(grep -a '^templateID: ' /tmp/e2b.log | tail -n 1 | cut -d' ' -f2)
export E2B_DOMAIN=$(grep '^CFNDOMAIN=' /opt/config.properties | cut -d= -f2)
cat > /tmp/sdk-check.py <<'EOF'
import json, os
os.environ["E2B_API_KEY"] = json.load(open("/cfg.json"))["teamApiKey"]
from e2b import Sandbox
sbx = Sandbox.create(template=os.environ["T"], timeout=300)
print("run:", sbx.commands.run("echo ok").stdout.strip()); sbx.files.write("/tmp/x", "hi"); sbx.pause()
sbx = Sandbox.connect(sbx.sandbox_id); print("after resume:", sbx.files.read("/tmp/x")); sbx.kill()
EOF
docker run --rm --network host -e T -e E2B_DOMAIN \
  -v "$PWD/infra-iac/db/config.json:/cfg.json:ro" -v /tmp/sdk-check.py:/check.py:ro \
  python:3.12-slim sh -c 'pip install -q e2b==2.46.0 && python /check.py' 2>&1 | tail -n 20 | redact
```

## 7. Failure playbook

| Symptom | Cause | Fix |
|---|---|---|
| `CREATE_IN_PROGRESS` for long, `WildcardCertificate` pending | ACM record missing | §4 step 2 |
| `CREATE_FAILED` or `ROLLBACK_*`; the log says `exit with error cloudformation state: <state>` | the oldest `CREATE_FAILED` event says | fix the input; delete the failed stack (GATE); create it again |
| `RepoClone=FAILED for branch <branch>` | the branch is missing, or no egress | GATE: recreate the stack, or deliver the tree: `git bundle create e2b.bundle <branch>` locally, copy it through `<e2b-bucket>`, then on the bastion `git clone -b <branch> e2b.bundle /opt/infra/sample-e2b-on-aws`, `chown -R ubuntu:ubuntu` it and start the chain |
| `Error: no StackName= line in /tmp/e2b.log ...` | the log lost the line | add `--stack-name <stack-name>` |
| `Error: Cannot connect to PostgreSQL database server.` | Aurora not reachable from the bastion | `aws rds describe-db-clusters --db-cluster-identifier <stack-name>-e2b-aurora-db --query 'DBClusters[0].Status'` (default `DBInstanceIdentifier`) must say `available`; else GATE |
| `Error: the Nomad cluster was not ready within 15 minutes.` | nodes did not launch or join | `aws autoscaling describe-scaling-activities --auto-scaling-group-name <stack-name>-client-asg --max-items 3 --query 'Activities[].StatusMessage'`; capacity errors need another AZ or type, `VcpuLimitExceeded` a quota increase: GATE |
| `Error: https://api.<base-domain>/health did not return 200 within 5 minutes.` | wildcard record missing or proxied, or the API unhealthy | §5.4, then `--only create-template` |
| `Error: Failed to pull <image> Docker image` | the bastion cannot pull it from Docker Hub | `create_template.sh --ecr-image <uri>` with an image in this region's ECR |
| `Error: no teamApiKey in .../config.json` | `init-db` did not finish | `--only init-db`, on a fresh stack only (§5.3) |
| SDK: create fails with "method not allowed" (observed), calls go to `api.e2b.app`, or 404 for `code-interpreter-v1` | SDK newer than the pin, `E2B_DOMAIN` unset, or no `template=` | §6 step 4 |
| `destroy-cnf.sh` refuses: the state still tracks resources | `destroy.sh` not run, or it failed | fix and rerun `destroy.sh`; never `--force` |
| `DELETE_FAILED` | a bucket got objects after emptying, or Aurora deletion protection | §8 step 5 |

## 8. Teardown (only with explicit human approval)

**GATE**: the human names the stack and asks for its deletion. Then, in order:

1. Look first. Any `Existing*BucketName` set: **stop (GATE)**: both scripts empty the buckets the
   stack outputs name (`destroy.sh` the templates and build-cache buckets and `fc-*` prefixes,
   `destroy-cnf.sh` all four), which are then the human's. Other E2B stacks in the account or VPC:
   follow the [README](../README.md#a-second-stack-in-the-same-account) for the order and
   `--keep-artifacts`. On `prod`, neither script turns off Aurora's deletion protection: **GATE**,
   the human turns it off or approves exactly the last command below.

```bash
aws cloudformation describe-stacks --stack-name <stack-name> --output text --query \
  "Stacks[0].Parameters[?ParameterKey=='Environment' || (starts_with(ParameterKey, 'Existing') && ends_with(ParameterKey, 'BucketName'))].[ParameterKey,ParameterValue]"
CLUSTER=$(aws cloudformation describe-stack-resource --stack-name <stack-name> \
  --logical-resource-id AuroraCluster --query StackResourceDetail.PhysicalResourceId --output text)
aws rds modify-db-cluster --db-cluster-identifier "$CLUSTER" --no-deletion-protection --apply-immediately
```

2. On the bastion, from the repository root, run the dry run and show the human the plan:
   `bash infra-iac/destroy.sh --dry-run 2>&1 | redact`. `destroy-cnf.sh --dry-run` refuses while
   terraform still manages resources (observed), so it waits for step 4.
3. Run `destroy.sh` detached (it runs `terraform destroy`) and poll `tail -n 30 /tmp/destroy.log | redact`.
   Check: `destroy.sh exit=0`. Keep the AMI and snapshot commands it prints for the human.

```bash
# add --keep-artifacts after --yes when step 1 calls for it
systemd-run --unit e2b-destroy --collect bash -c \
  'export HOME=/root; cd /opt/infra/sample-e2b-on-aws && bash infra-iac/destroy.sh --yes >/tmp/destroy.log 2>&1; echo "destroy.sh exit=$?" >>/tmp/destroy.log'
```

4. On the bastion, run `bash infra-iac/destroy-cnf.sh --dry-run 2>&1 | redact` and show the human
   the plan, then `bash infra-iac/destroy-cnf.sh --yes`. It empties the buckets, but its
   `delete-stack` fails with AccessDenied: the bastion role may only describe and list stacks
   (observed). So on your machine, check that the buckets are empty, then run
   `aws cloudformation delete-stack --stack-name <stack-name>`. Never `--force`: it orphans
   terraform's resources.
5. On your machine, poll `describe-stacks` (§4 step 3) until it fails with "does not exist". On
   `DELETE_FAILED`, query the events for `DELETE_FAILED`: a bucket that got objects after emptying
   (only one this stack created) is emptied, versions included, then
   `aws cloudformation delete-stack --stack-name <stack-name>`; `AuroraCluster` means step 1.
6. Hand back to the human: delete the ACM validation and `*.<base-domain>` records, decide on the
   `<stack-name>-orch-*` AMI and snapshots, remove the template from `<template-bucket>`, then go
   through the README's [manual verification](../README.md#-resource-cleanup).

## 9. Where things live

| What | Where |
|---|---|
| Repository on the bastion | `/opt/infra/sample-e2b-on-aws`, owned by `ubuntu` |
| Deploy log | `/tmp/e2b.log`; the boot-time run is also in `/var/log/cloud-init-output.log`. Both hold secrets |
| Checkpoints | `/opt/.e2b-step-<name>.done` |
| Config | `/opt/config.properties`: `# Configuration generated on` (stack outputs, from `init`), `# Terraform outputs added on` (buckets, secrets, tokens, from `terraform`), `# E2B配置` (`teamId`, `teamApiKey`, from `init-db`; gone after the next `terraform`) |
| Team API key | `infra-iac/db/config.json`, key `teamApiKey` |
| Nomad environment, rendered jobs | `/tmp/nomad_env.sh` (`NOMAD_ADDR`, `NOMAD_TOKEN`, `CONSUL_HTTP_TOKEN`); `nomad/deploy/*-deploy.hcl` (gitignored). Both hold secrets |
| Terraform state | `s3://<e2b-bucket>/terraform-state/<stack-name>/terraform.tfstate` |
| Secrets Manager | `e2b-<stack-name>-db-credential`; `<stack-name>-` plus `consul-secret-id`, `nomad-secret-id`, `consul-gossip-key`, `consul-dns-request-token`, `api-secret`, `launch-darkly-api-key` |
| Auto Scaling groups | `<stack-name>-server-asg`, `-client-asg`, `-api-asg`, `-build-asg` (1 node; empty with `build_on_client = true`) |
| Orchestrator AMI | `<stack-name>-orch-*`; terraform takes the newest |
| Buckets | `<stack-name>-e2b-`, `-loki-`, `-templates-`, `-build-cache-<account-id>`, unless passed as `Existing*BucketName` |
| ECR | `e2b-core/api`, `e2b-core/db-migrator`, `e2b-core/client-proxy` (one per account and region, shared by every stack there), `e2bdev/base` |
