# KubeShellGate

KubeShellGate 是集群命令网关。
平台管理员在浏览器中执行 `kubectl` 命令和 `helm` 命令。
网页终端实时显示命令输出。
网关把每条命令写入审计库。

本文使用下面的名称。后文不使用其他名称。

| 名称 | 含义 |
| --- | --- |
| 网关 | KubeShellGate 进程 |
| 管理员 | 登录网关的用户 |
| 审计库 | 文件 `/data/kubeshellgate.db` |
| 会话 | 一次网页终端连接 |
| 命令 | 管理员在会话中输入的一行命令 |

## 1. 交付形态

网关以一个容器镜像交付。
集群中部署一个 Deployment。
Deployment 的副本数必须是 1。
审计库位于一个 PVC 上。
网关不连接其他外部服务。

镜像内包含网关、`kubectl` 和 `helm`。
容器以用户 `65532` 运行。
命令权限来自 ServiceAccount。
该 ServiceAccount 绑定 ClusterRole `cluster-admin`。

## 2. 安全要求

**警告**

默认口令是 `changeme`。
发布 Service 之前，把默认口令改成实际口令。
网关以集群管理员权限执行命令。
只允许平台管理员登录。

## 3. 构建镜像

在项目根目录执行：

```bash
docker build -t kubeshellgate:latest .
```

把镜像放入集群可以拉取的镜像仓库。
部署前，把清单中的镜像名改成该仓库中的镜像名。

## 4. 用 YAML 部署

1. 打开 `deploy/manifests/03-secret.yaml`。
2. 把 `ADMIN_PASSWORD` 改成实际口令。
3. 打开 `deploy/manifests/06-deployment.yaml`。
4. 把 `image` 改成第 3 节构建的镜像名。
5. 执行：

```bash
kubectl apply -f deploy/manifests
kubectl -n kubeshellgate port-forward svc/kubeshellgate 8080:80
```

6. 在浏览器中打开 `http://127.0.0.1:8080`。

YAML 文件按文件名顺序生效。
不要改变文件名前缀的数字。

## 5. 用 Helm 部署

1. 打开 `deploy/chart/values.yaml`。
2. 把 `admin.password` 改成实际口令。
3. 把 `image.repository` 和 `image.tag` 改成实际镜像。
4. 执行：

```bash
helm upgrade --install kubeshellgate ./deploy/chart --namespace kubeshellgate --create-namespace
```

`replicaCount` 不是 `1` 时，Helm 拒绝安装。
需要 Ingress 时，把 `ingress.enabled` 设为 `true`。
使用 HTTPS 时，把 `cookieSecure` 设为 `true`。

打开页面：

```bash
kubectl -n kubeshellgate port-forward svc/kubeshellgate 8080:80
```

## 6. 管理员账号

账号保存在审计库的 `users` 表中。
`users` 表保存用户名和口令哈希。
`users` 表不保存明文口令。

第一次启动时，`users` 表为空。
网关读取环境变量 `ADMIN_USERNAME` 和 `ADMIN_PASSWORD`。
网关创建一名管理员。
`users` 表已有管理员时，网关忽略这两个环境变量。
此后修改 Secret 不会改变已有口令。

## 7. 会话

管理员打开终端页后，网关启动一个 bash 会话。
bash 可以执行 `kubectl` 和 `helm`。
命令输出经 WebSocket 返回浏览器。

出现下列任一情况时，网关结束会话并停止子进程：

1. 连续 30 分钟没有键盘输入。
2. 会话时长达到 8 小时。
3. 浏览器关闭页面或连接断开。
4. 管理员执行 `exit`。
5. 网关进程收到停止信号。

网关在结束会话前写入尚未落盘的输出。

## 8. 审计记录

每条命令保存下列数据：

| 字段 | 内容 |
| --- | --- |
| 用户 | 登录的管理员 |
| 集群 | 环境变量 `CLUSTER_NAME` |
| 命名空间 | 命令中的 `-n` 或 `--namespace`。命令未指定时，使用当前命名空间。未设置当前命名空间时，使用 `default`。`-A` 记录为 `*` |
| 命令 | 完整命令文本 |
| 输出 | 该命令的全部输出 |
| 退出码 | 命令的退出码。会话被回收时，退出码为空 |

`kubectl config set-context --current --namespace=<命名空间>` 成功后，后续命令使用新的当前命名空间。
该命令失败时，当前命名空间保持不变。

审计页可以按用户、命名空间和命令文本查询。
选择一条命令后，页面显示该命令的输出。

## 9. 配置

| 环境变量 | 默认值 | 作用 |
| --- | --- | --- |
| `LISTEN_ADDR` | `:8080` | 监听地址 |
| `DATA_DIR` | `/data` | 审计库和管理员主目录的位置 |
| `CLUSTER_NAME` | `in-cluster` | 写入审计记录的集群名 |
| `ADMIN_USERNAME` | 无 | 首次启动时的管理员用户名 |
| `ADMIN_PASSWORD` | 无 | 首次启动时的管理员口令 |
| `SESSION_IDLE_TIMEOUT` | `30m` | 无键盘输入的最长时间 |
| `SESSION_MAX_LIFETIME` | `8h` | 会话的最长时长 |
| `LOGIN_TTL` | `12h` | 登录 cookie 的有效时间 |
| `COOKIE_SECURE` | `false` | 使用 HTTPS 时设为 `true` |
| `SHELL_RC` | `/opt/kubeshellgate/shell-integration.bash` | 会话使用的 bash 启动文件 |
| `ALLOWED_ORIGINS` | 空 | 允许的 WebSocket 来源。空值表示只允许与请求主机相同的来源。多个来源用逗号分隔 |

`SESSION_IDLE_TIMEOUT`、`SESSION_MAX_LIFETIME` 和 `LOGIN_TTL` 必须大于 0。
时间格式使用 Go 的 duration，例如 `30m` 和 `8h`。

## 10. 在开发机上运行

交互终端只在 Linux 上可用。
在 Windows 上，网关可以完成登录和审计查询。
在 Windows 上，终端接口返回“交互终端需要 Linux”。

在 Linux 上执行：

```bash
export DATA_DIR=/tmp/kubeshellgate
export ADMIN_USERNAME=admin
export ADMIN_PASSWORD=<实际口令>
export CLUSTER_NAME=dev
export SHELL_RC=$PWD/shell/shell-integration.bash
go run ./cmd/kubeshellgate
```

然后在浏览器中打开 `http://127.0.0.1:8080`。

修改网页后，执行：

```bash
npm install
npm run build
```

执行测试：

```bash
go test ./...
```
