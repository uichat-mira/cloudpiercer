# 穿云社区版

同一服务端镜像使用本地多用户账号。无需 Mira ID、上游 JWKS 或第三方登录。客户端仍可使用穿云自己的 OAuth 和 PAT。已有官方实例保留原配置，两个实例各自持有账号、授权和设备记录。

## 首次部署

按 [服务端镜像说明](server-image.md) 选择已验证的镜像摘要，在独立目录放置 compose.yml 和 operator.env。以下示例中的用户、路径、域名和端口需对应实际环境。

    CP_UID=1002
    CP_GID=1002
    CP_CONFIG_DIR=/srv/cloudpiercer-ce
    CP_PUBLIC_HOST=ce.example.org
    CP_AUTH_FLAG=-identity
    CP_AUTH_FILE=local
    CP_WORK_PORT=28443
    CP_HTTP_PORT=28444

原生服务使用 server -identity local，其他参数见 deploy/compose.yml。配置目录归服务账号所有，目录权限 0700，私钥及状态文件 0600。准备独立的设备信任根 ca.pem、服务端 server.pem 和 server.key，以及用于签发设备证书的中间 CA 和私钥。根私钥离线保管。pairing.json 使用容器内绝对路径，例如

    {"issuer_cert":"/srv/cloudpiercer-ce/issuer.pem","issuer_key":"/srv/cloudpiercer-ce/issuer.key"}

创建 state/owner 目录。仅在全新实例创建 state/bindings.json，初始内容为 {"devices":[],"retired":[]}。配置 HTTPS 反代保留原 Host，指向回环 HTTP 端口，按原部署方式接入设备反向通道。不要将明文端口暴露到公网。

使用独立项目名，在部署目录执行

    CP_IMAGE="$IMAGE_DIGEST" docker compose --env-file operator.env -p cloudpiercer-ce up -d

访问 /owner，在服务器私下读取 state/owner/owner-bootstrap 并初始化管理员。进入用户管理创建个人账号，默认关闭公开注册。普通用户从 /pair/verify 登录，在设置中修改密码。管理员可禁用、恢复和重置密码。重置后重新登录并重新授权客户端。

## 升级和回滚

记录当前摘要、配置和端口。停服后对私有配置与 state 做一致性备份，保留权限。将 IMAGE_DIGEST 指向新摘要，重复启动命令。验证 /mcp 未携带凭据返回 401、/.well-known/mira-application 返回 404，再用已有账号核对设备与授权。若失败，使用同一目录和项目名切回原兼容摘要。不要覆盖现有状态或恢复已撤销凭据。首次部署可用同一项目的 compose down 停止，保留私有目录。
