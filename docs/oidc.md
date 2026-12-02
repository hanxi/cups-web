# OIDC 单点登录

简体中文 · [English](en/oidc.md)

CUPS Web 内置 OIDC 客户端，可对接 Pocket ID、Keycloak、Authentik、Entra ID 等标准 OIDC 提供方（IdP）。OIDC 只是「建立会话的另一种方式」，校验通过后走与密码登录相同的会话与 CSRF 通道，API Key、访客模式不受影响。

## 配置

| 变量 | 默认 | 说明 |
| --- | --- | --- |
| `OIDC_ENABLED` | `false` | 总开关，关闭时不注册任何 OIDC 路由 |
| `OIDC_ISSUER` | 空 | IdP 地址（用于 discovery），启用时必填 |
| `OIDC_CLIENT_ID` | 空 | 启用时必填 |
| `OIDC_CLIENT_SECRET` | 空 | 机密客户端必填；始终同时使用 PKCE |
| `OIDC_REDIRECT_URL` | 空 | 必须与 IdP 登记的回调完全一致，如 `https://cups.example.com/api/oidc/callback`，启用时必填 |
| `OIDC_SCOPES` | `profile email groups` | 额外 scope（`openid` 自动加入） |
| `OIDC_ADMIN_GROUP` | 空 | 该组成员为 `admin`，其余为 `user`；空表示不做角色映射 |
| `OIDC_ALLOWED_GROUP` | 空 | 非空时只有该组成员可登录 |
| `OIDC_AUTO_CREATE` | `true` | 首次登录是否自动创建本地用户；`false` 时未绑定账号被拒绝 |
| `OIDC_USERNAME_CLAIM` | `preferred_username` | 用作本地用户名的 claim |
| `OIDC_LOCAL_LOGIN` | `true` | 本地登录模式，见下 |
| `OIDC_BUTTON_TEXT` | 空 | 登录页按钮文案，空则用界面默认文案 |

### 本地登录模式 `OIDC_LOCAL_LOGIN`

| 值 | 行为 |
| --- | --- |
| `true` | 密码与 Passkey 照常可用（向后兼容） |
| `admin-only` | 仅 `admin` 可用密码 / Passkey；登录页默认只显示 OIDC 按钮，访问 `#/login?local=1` 显示本地表单（IdP 故障时的逃生入口）。推荐 |
| `false` | 完全关闭本地登录，IdP 不可用时无人能登录，慎用 |

被拒绝时 `/api/login` 与 Passkey 登录返回 `403 local login disabled`。API Key 与访客模式不受此开关影响。

启用访客模式后，直接打开 `#/login?local=1` 仍可使用管理员兜底入口，OIDC 回调失败时也会停留在登录页显示错误。

## 流程与安全要点

- `GET /api/oidc/login`：生成 `state` / `nonce` / PKCE verifier，存入 5 分钟的 HttpOnly cookie（`Path=/api/oidc`，`SameSite=Lax`），302 到 IdP。
- 每个标签页发起的登录使用独立 cookie，可以按任意顺序完成。开始新登录时，浏览器已有的待完成流程会保留至多三个，为本次流程留出位置。被清理的标签页可以重新登录。
- `GET /api/oidc/callback`：校验 `state`，换 token，校验 ID Token 签名 / `iss` / `aud` / `exp` / `nonce`，再建立会话。失败统一回到 `/#/login?oidc_error=<code>`。
- 身份以 `(issuer, subject)` 标识，存于 `oidc_identities`。🚫 **不按用户名自动绑定已有本地账号**，否则 IdP 中同名用户即可接管本地管理员。用户名冲突时自动加 `-2`、`-3` 后缀。
- ID Token 必须包含非空 `sub`。首次登录缺少可用的用户名和邮箱，或同名前 50 个候选名均不可用时，系统根据 `(issuer, sub)` 生成备用用户名。已绑定的用户沿用原名。
- OIDC 用户的本地密码是随机值，无法用密码登录。配置了 `OIDC_ADMIN_GROUP` 时每次登录同步角色，受保护账号（`admin`、`guest`）不会被覆盖。
- 若准入或角色映射需要从 UserInfo 补充组信息，查询失败或身份不匹配时，本次登录会提示重试并保留已存角色。IdP 成功返回空组时，仍按实际组成员关系处理。
- IdP discovery 懒加载：IdP 暂时不可用不会拖垮启动，下次请求重试。
- 反向代理场景 `OIDC_REDIRECT_URL` 写外部地址，并保证 `X-Forwarded-Proto` 正确，参见 [reverse-proxy.md](reverse-proxy.md)。

## 不在范围内

登出不通知 IdP（只清本地会话）；会话在 24 小时内不会因 IdP 中禁用用户而失效；不支持 SCIM、多租户。
