# 接口文档

[返回文档目录](README.md)

本文档描述平台当前已实现的 HTTP API，覆盖健康检查、认证、本人资料、校友档案、导入导出、档案文件、数据大屏、管理员授权、操作历史和院史共编。接口以[路由注册](../server/internal/router/router.go)、[请求与响应类型](../server/internal/dto/)及服务层校验为准；新增或变更接口随对应 PR 一并更新本文档。

在线调试入口：API 服务提供 Swagger UI（`/swagger/index.html`）与规范端点（`/swagger/doc.json`），可以浏览全部接口、查看参数与响应结构，并在 Authorize 中填入 `Bearer <access_token>` 后直接发起请求；从文档发起的请求同样受登录、角色、数据域与功能权限校验。是否挂载由 `SWAGGER_ENABLED` 控制，未设置时非生产环境开启、生产环境关闭，详见[部署说明](deployment.md#在线接口文档)。接口规范由 handler 注解生成，注解缺失或与路由不一致时后端测试会失败；重新生成方式见[后端开发说明](../server/README.md)。

## 目录

- [通用约定](#通用约定)
- [健康检查](#健康检查)
- [认证与账号](#认证与账号)
- [校友本人资料](#校友本人资料)
- [校友档案查询与管理](#校友档案查询与管理)
- [校友导入导出](#校友导入导出)
- [校友档案文件](#校友档案文件)
- [数据大屏](#数据大屏)
- [管理员账号与授权](#管理员账号与授权)
- [操作历史](#操作历史)
- [院史共编](#院史共编)

## 通用约定

- 基础路径为 `/api/v1`，本地开发默认 `http://127.0.0.1:8080/api/v1`。
- 下文路径均相对于基础路径，`:id`、`:fileId`、`:attachmentId` 替换为实际的正整数 ID。
- 无需登录的接口仅有 `GET /health/live`、`GET /health/ready`、`POST /auth/login`、`POST /auth/setup-password` 和 `POST /auth/verify-code/send`。其余接口携带 `Authorization: Bearer <access_token>`。
- 除 Excel 导入使用 `multipart/form-data`、对象存储直传使用文件二进制外，请求体使用 `Content-Type: application/json`；GET 筛选条件使用查询参数。
- JSON 响应使用 `{ code, message, data }`，成功 `code=0`、通常 HTTP 200；新增校友、管理员和院史草稿返回 HTTP 201。`data` 无内容时省略，错误响应通常只有 `code` 和 `message`。导出和模板下载成功返回文件流，不使用 JSON envelope；失败仍返回 JSON。
- 时间字段使用 RFC 3339 格式；可空字段可能返回 `null`，带 `omitempty` 的字段可能省略。文件大小单位为字节，预签名地址的 `expires_in` 单位为秒。

分页接口（校友列表、管理员列表、操作历史）使用 `page`、`page_size`，默认 `1`、`20`；非正数回退默认值，`page_size` 最大 `100`。`data` 结构如下；院史列表、附件列表和分布统计直接返回数组，不套分页结构。

```json
{
  "code": 0,
  "message": "success",
  "data": { "items": [], "page": 1, "page_size": 20, "total": 0 }
}
```

常见错误码：

| HTTP | code  | 含义                                |
| ---- | ----- | ----------------------------------- |
| 400  | 40000 | 请求参数不正确                      |
| 401  | 40100 | 未登录或令牌失效                    |
| 403  | 40300 | 权限不足（含跨数据域）              |
| 404  | 40400 | 资源不存在或不在可访问范围内        |
| 404  | 40401 | 档案文件不存在或尚未完成上传        |
| 409  | 40000 | 当前状态不允许此操作                |
| 409  | 40900 | 版本冲突、多段校友整人删除、至少保留一段有效学籍 |
| 413  | 41300 | 档案文件或院史附件超过大小/数量限制 |
| 415  | 41500 | 附件类型不支持                      |
| 429  | 42900 | 请求过于频繁                        |
| 500  | 50000 | 服务器内部错误                      |
| 503  | 50300 | 数据库或对象存储不可用              |

角色与数据域：

- 游客（未登录）只能调用上列公开接口，不可读取校友个人资料或院史内容。
- 校友（`alumni`）只能维护本人资料、参与院史共编，不能调用管理员通用档案查询或档案文件接口。本人资料使用 `/alumni/me`，不能通过 `/alumni/:id` 查询，即使 ID 为本人档案。
- 管理员（`admin`）按已分配的有效数据域维护校友档案、查询统计及审计记录；超级管理员（`super_admin`）拥有全部数据域与功能权限，并独占管理员账号管理接口。
- 数据域编码：`undergraduate`（本科生）、`academic_graduate`（学术学位研究生）、`mpa`（MPA 专业学位研究生）。不要硬编码数据库 ID；当前授权域取自 `GET /auth/me` 的 `domains`，超级管理员可通过 `GET /super-admin/data-domains` 获取有效域。
- 功能权限 `alumni.sensitive.read` 控制手机号、邮箱、工作单位、职务、通讯地址的读取及管理员写入；无权限的列表/详情对应字段为 `null`，导出列为空，也不能用敏感字段筛选。本人资料读取不屏蔽本人字段。
- 功能权限 `alumni.files.manage` 独立控制档案文件的列表、上传、下载和删除；敏感字段权限不自动包含文件管理权限，反之亦然。
- JWT 仅用于标识用户；每次受保护请求从数据库加载最新角色、状态、数据域与权限，授权变更无需重新登录。

限流由部署配置控制，触发后返回 HTTP 429 / `42900`，中间件可能携带 `Retry-After`（秒）。发送验证码还存在业务频次限制，其失败当前返回 HTTP 400 / `40000`；Excel 导入超限同样返回 400，不是 413。

## 健康检查

| 方法 | 路径            | 权限 | `data` / 说明                                                                                                       |
| ---- | --------------- | ---- | ------------------------------------------------------------------------------------------------------------------- |
| GET  | `/health/live`  | 公开 | `{ status: "ok", app, env, started_at }`，仅表示进程存活                                                            |
| GET  | `/health/ready` | 公开 | `{ status: "ok", database, redis }`，已启用依赖为 `connected`，未启用为 `disabled`；连接失败返回 HTTP 503 / `50300` |

就绪检查不检查对象存储、短信或邮件服务。数据库和 Redis 均关闭时，骨架服务仍可返回就绪成功，不代表业务接口可用。

## 认证与账号

| 方法 | 路径                     | 权限             | 请求 / `data`                                                     |
| ---- | ------------------------ | ---------------- | ----------------------------------------------------------------- |
| POST | `/auth/verify-code/send` | 公开             | 发送验证码，见下文                                                |
| POST | `/auth/login`            | 公开             | 密码或验证码登录，见下文                                          |
| POST | `/auth/setup-password`   | 公开，需注册令牌 | 首次设置密码并创建校友账号，返回完整登录结果                      |
| GET  | `/auth/me`               | 已登录           | 当前用户及实时有效的 `domains`、`permissions`                     |
| POST | `/auth/change-password`  | 已登录           | `{ old_password, new_password, confirm_password }`，成功无 `data` |
| POST | `/auth/logout`           | 已登录           | 无请求体，返回 `{ logged_out: true }`                             |

### 验证码与登录方式

发送验证码：

```json
{ "target": "alumni@example.com", "purpose": "login" }
```

- `target` 必填，为中国大陆手机号（`^1[3-9]\d{9}$`）或邮箱；`purpose` 当前只接受 `login`。
- 返回 `{ expire_at, resend_after: 60 }`；验证码有效期 5 分钟，同一目标至少间隔 60 秒，每日最多发送 10 次。
- 必须按部署说明配置 Redis 和短信/邮件通道。通道未配置时存在开发用固定验证码回退，不能将该模式作为生产发送能力；见[部署说明](deployment.md)。

`POST /auth/login` 请求字段：

| 字段         | 类型   | 说明                                                                          |
| ------------ | ------ | ----------------------------------------------------------------------------- |
| `grant_type` | string | 省略或 `password`：密码登录；`sms_code`：短信验证码；`email_code`：邮箱验证码 |
| `account`    | string | 管理员账号；密码登录也会按格式识别手机号/邮箱                                 |
| `mobile`     | string | 手机号；短信登录必填；传入时优先于 `email`、`account`                         |
| `email`      | string | 邮箱；邮箱验证码登录必填；密码登录时优先于 `account`                          |
| `password`   | string | 密码登录必填                                                                  |
| `code`       | string | 验证码登录必填                                                                |

密码登录示例（不要在文档或代码中写入真实密码）：

```bash
curl -X POST http://127.0.0.1:8080/api/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"account":"<管理员账号>","password":"<密码>","grant_type":"password"}'
```

邮箱验证码登录示例：

```json
{
  "email": "alumni@example.com",
  "code": "<收到的验证码>",
  "grant_type": "email_code"
}
```

正常登录的 `data` 包含 `access_token`、`token_type`（`Bearer`）、`expires_at`、`user`。`user` 字段为 `id`、`account`、`role`、可选的 `real_name` / `alumni_id` / `mobile`，以及 `domains`、`permissions`。**登录响应不加载管理员授权（二者为空数组），客户端应再请求 `GET /auth/me` 获取当前能力**。`GET /auth/me` 的 `data` 示例：

```json
{
  "code": 0,
  "message": "success",
  "data": {
    "id": 1,
    "account": "example_admin",
    "role": "admin",
    "domains": [{ "id": 1, "code": "undergraduate", "name": "本科生" }],
    "permissions": ["alumni.sensitive.read"]
  }
}
```

验证码登录必须能匹配已有校友档案的手机号/邮箱。若尚无账号，返回非空 `registration_token`，此时 `access_token` 为空，不能据此访问受保护接口。应在 5 分钟内向 `POST /auth/setup-password` 提交：

```json
{
  "registration_token": "<首次验证码登录返回的令牌>",
  "new_password": "<新密码>",
  "confirm_password": "<相同的新密码>"
}
```

首次设密与修改密码均要求新密码至少 8 位、同时含字母和数字，两次输入一致。创建管理员的密码校验单独见[管理员账号与授权](#管理员账号与授权)。

常见失败：登录凭据错误返回 401；验证码正确但找不到匹配的校友档案返回 401 / `40100`；账号禁用返回 403；数据库角色未知或为空同样返回 403，且不会进入业务处理器。登录凭据验证通过后，角色无效返回「账号角色无效，请联系管理员」，不签发访问 token；角色按大小写敏感的精确值匹配。短时累计 5 次登录失败会临时锁定（5 分钟窗口），返回 429；验证码错误/过期返回 400。退出当前仅返回成功标记，**不撤销已签发 JWT**，客户端必须清除本地令牌；当前无刷新令牌接口。

## 校友本人资料

以下接口仅限 `alumni`；`GET/PUT /alumni/me` 还要求账号绑定有效校友档案。管理员调用不是“查看自己管理的校友”，会被拒绝。

| 方法 | 路径                 | 请求                                                                   | `data`                          |
| ---- | -------------------- | ---------------------------------------------------------------------- | ------------------------------- |
| GET  | `/alumni/me`         | 无                                                                     | 本人 `AlumniDetail`，字段见下节 |
| PUT  | `/alumni/me`         | 可选 string 字段：`work_unit`、`position`、`mailing_address`、`mobile` | 更新后的本人详情                |
| PUT  | `/alumni/me/contact` | `mobile`、`email` 至少传一个，另传 `code`                              | 成功无 `data`                   |

- 本人资料更新只处理上表允许的字段；不支持修改姓名、年级、数据域等学籍/归属信息。未提交或传 `null` 的字段不修改，传空字符串可清空。
- 联系方式接口会校验手机号/邮箱格式和账号占用。验证码发送目标为账号**原有**对应联系方式；原值未设置时验证新值。仍通过 `/auth/verify-code/send`、`purpose=login` 获取验证码。建议手机号和邮箱分次提交，避免同一个 `code` 在两项校验中被重复消费。
- `GET /alumni/me` 返回个人主档案与本人全部学籍段（只读，不含管理员备注）；本人字段编辑权限不因多段学籍扩大。
- `/alumni/me/contact` 同时更新账号联系方式并尝试同步绑定档案；`PUT /alumni/me` 中的 `mobile` 只更新档案，不等于变更登录手机号，也不执行验证码校验。需要调整登录联系方式时使用专用接口。
- 未登录返回 401；非校友返回 403；`GET/PUT /alumni/me` 另在账号未绑定校友档案时返回 403，档案不存在返回 404；`/alumni/me/contact` 不要求绑定档案，目标账号不存在返回 404。联系方式被占用、验证码错误或字段不合法返回 400。

## 校友档案查询与管理

一人多段学籍上线后，`alumni_profiles` 只保存稳定的个人主档案与账号绑定；
培养类别、年级、班级、届数、专业、培养方式、辅导员、导师、管理员备注和档案文件
按 `alumni_enrollments` 学籍段独立保存。列表按人去重，一行一位校友。

| 方法   | 路径                | 权限                      | `data` / 说明                                                                         |
| ------ | ------------------- | ------------------------- | ------------------------------------------------------------------------------------- |
| GET    | `/alumni`           | 管理员/超级管理员         | 校友分页列表，每项含可访问学籍摘要                                                    |
| GET    | `/alumni/:id`       | 数据域内管理员/超级管理员 | `AlumniDetail`，含全部可访问学籍段                                                    |
| POST   | `/admin/alumni`     | 管理员/超级管理员         | 新增个人档案与至少一段初始学籍，HTTP 201，返回详情                                    |
| PUT    | `/admin/alumni/:id` | 数据域内管理员/超级管理员 | 保存全部修改（个人信息、提交的学籍、新增/更正/显式删除、文件变更），返回详情；版本冲突或删除最后一段有效学籍返回 409 |
| DELETE | `/admin/alumni/:id` | 数据域内管理员/超级管理员 | 仅删除只有一段学籍的校友并级联清理文件；多段校友返回 409，避免误删隐藏学籍或共享身份 |

### 查询参数与返回字段

| 参数                                 | 类型   | 匹配方式 / 约束                                                                     |
| ------------------------------------ | ------ | ----------------------------------------------------------------------------------- |
| `page`、`page_size`                  | int    | 通用分页                                                                            |
| `keyword`                            | string | 姓名、行业、导师、辅导员模糊匹配；有敏感字段权限时额外匹配工作单位、职务、手机号    |
| `grade`、`class_name`、`cohort`      | string | 学籍年级、班级、届数，精确匹配                                                      |
| `counselor`、`mentor`                | string | 学籍辅导员、导师，精确匹配                                                          |
| `major`、`training_mode`             | string | 学籍专业、培养方式，精确匹配                                                        |
| `training_level`                     | string | 培养层次：`undergraduate` / `master` / `doctor` / `unverified`，精确匹配             |
| `industry`                           | string | 个人行业，精确匹配                                                                  |
| `work_unit`、`position`              | string | 个人工作单位、职务模糊匹配，需 `alumni.sensitive.read`                              |
| `mobile`                             | string | 个人手机号精确匹配，需 `alumni.sensitive.read`                                      |
| `data_domain_id`                     | uint64 | 指定学籍数据域；普通管理员只能选择已授权域，越域返回 403                            |

所有学籍筛选条件必须由**同一段学籍**满足。例如 `grade=2015&training_level=undergraduate`
不会命中“2015 级硕士”的档案。普通管理员不传 `data_domain_id` 时查询其全部授权域，
无授权域不能查询；超级管理员默认全域。列表按个人档案 ID 降序排列。

### 学籍展示顺序

详情、列表摘要、本人资料、编辑弹窗初次加载与导出使用同一顺序，且不因草稿输入实时重排：

1. 培养层次：本科 → 硕士 → 博士 → 待核验（未识别的历史值排在待核验之后）；
2. 同层次内按可解析的入学年级从早到晚，年级需以 4 位年份开头（`2015`、`2015级`、`2015-2019`）；
3. 年级缺失或无法解析时排在同层次末尾，最后按学籍 ID 升序保证稳定。

同一人同层次可以有多段学籍；没有本科时直接从现有最靠前的层次开始。导出中同一人的学籍行顺序与详情一致。

列表项字段：`id`、`name`、`gender`、`industry`、`work_unit`、`position`、`mobile`、
`email`、`version`、`updated_at`、`enrollments`。无敏感权限时联系方式和任职字段为 `null`。
`enrollments` 只包含当前查看者有权访问的学籍摘要：
`id`、`data_domain_id`、`data_domain_name`、`training_level`、`grade`、`class_name`、
`cohort`、`counselor`、`mentor`、`major`、`training_mode`。隐藏学籍不会以数量、名称或筛选项泄露。

`AlumniDetail` 字段：`id`、`name`、`gender`、`mobile`、`email`、`industry`、`work_unit`、
`position`、`mailing_address`、`status`、`version`、`created_at`、`updated_at`、`enrollments`。
学籍详情增加 `counselor`、`mentor`、`remark`（仅管理员可见）、`version`、`created_at`、`updated_at`。
无敏感权限时 `mobile`、`email`、`work_unit`、`position`、`mailing_address` 为 `null`。

```json
{
  "id": 42,
  "name": "示例校友",
  "gender": "男",
  "mobile": "13800000000",
  "industry": "党政机关",
  "version": 3,
  "enrollments": [
    {
      "id": 11,
      "data_domain_id": 1,
      "data_domain_name": "本科生",
      "training_level": "undergraduate",
      "grade": "2015",
      "major": "行政管理",
      "version": 2
    },
    {
      "id": 12,
      "data_domain_id": 2,
      "data_domain_name": "学术学位研究生",
      "training_level": "master",
      "grade": "2019",
      "major": "行政管理",
      "version": 1
    }
  ]
}
```

### 新增与保存全部修改

```json
{
  "version": 3,
  "name": "示例校友",
  "gender": "男",
  "mobile": "13800000000",
  "email": "alumni@example.com",
  "industry": "党政机关",
  "work_unit": "示例单位",
  "position": "主任",
  "mailing_address": "济南市",
  "enrollments": [
    {
      "id": 11,
      "version": 2,
      "data_domain_id": 1,
      "training_level": "undergraduate",
      "grade": "2015",
      "class_name": "行政管理一班",
      "major": "行政管理",
      "activate_file_ids": [301],
      "remove_file_ids": [205]
    },
    {
      "data_domain_id": 2,
      "training_level": "master",
      "grade": "2019",
      "mentor": "王老师"
    }
  ]
}
```

- `name` 必填；个人信息为共享字段，修改一次即同步到该校友全部学籍。
- 学籍数组每项必填 `data_domain_id`、`training_level`、`grade`。新增学籍必须明确选择
  `undergraduate` / `master` / `doctor`，不能新建 `unverified`；历史待核验记录可以继续维护。
- `id` 为空表示本次新增；已有学籍必须同时提交当前 `version`。
- 培养类别可通过编辑更正，保留同一学籍 ID、附件关联和操作历史。层次与类别必须是合法组合：
  本科只能对应本科生；硕士对应学术学位研究生或 MPA 专业学位研究生；博士对应学术学位研究生；
  待核验为历史状态，不限制类别。不合法组合返回 HTTP 400 / `40000`，不会写入。
- 更正类别的权限：超级管理员可更正到任意可用类别；普通管理员必须同时拥有原类别与目标类别，
  否则返回 403。单域管理员不能借层次变化获得其他类别。原类别不可用时目标类别必须为启用状态，否则返回 400。
- 删除已保存学籍使用 `{"id": 11, "version": 2, "deleted": true}`：只软删除明确选中的这一段，
  `deleted` 为 `true` 时不得同时提交文件变更或依赖其他字段；保存前可撤销标记，取消、关闭或失败都不落库。
  服务端保证至少保留一段有效学籍，否则返回 HTTP 409 / `40900`，响应不会暴露隐藏学籍数量。
- 删除学籍只影响该段：个人身份、账号、其他学籍和该段正式附件都保留；附件与原学籍的关联和存储对象
  继续存在，但该段退出列表、详情、下载、导出、本人资料和数据大屏统计。删除前不再有恢复界面或硬删除入口；
  对象保留与后续清理策略见下节。
- 若保存后操作者已没有任何可访问学籍（例如删除了自己唯一可维护的一段），接口仍返回 HTTP 200 / `code=0`，
  但 `data` 为 `null`。调用方应视为保存成功并回到列表，不要按详情不可读报错。
- 顶层 `version` 为个人档案版本。任一版本不匹配返回 HTTP 409 / `40900`，不会静默覆盖其他管理员刚保存的数据。
- 只提交本次明确修改的已有学籍；未提交的学籍保持不变，不会被当作删除。前端清空数组不能触发级联删除。
- 敏感字段写入需 `alumni.sensitive.read`；传空字符串清空同样受该权限限制。
- 提交任何附件激活/移除均须有 `alumni.files.manage` 权限，否则整个保存返回 403。`activate_file_ids` 只能引用该学籍下本人已确认的草稿文件；`remove_file_ids` 可移除正式附件或草稿。
  文件在保存事务提交后才转为正式或删除对象，事务失败不会留下部分更新。
- 新增或更正到无效、已停用数据域返回 400；跨域、隐藏学籍或不属于该学籍的文件返回 404；
- 写入目标规则（新增、编辑、导入共用）：
  - 请求体无法区分 `0`、`null` 与省略，三者都按“未填”处理。
  - 新增学籍：未填时仅单域管理员自动落到唯一授权域；多域管理员与超级管理员必须显式选择，否则返回 400。
  - 编辑已有学籍：未填表示保留原数据域；显式更正时，普通管理员必须同时拥有原域与目标域。
  - 导入：未指定整表目标域时，可按“所属领域”列逐行指定；两者都没有返回 400。
  - 错误优先级：越域先返回 403；授权范围内的无效、停用或不存在目标再返回 400。

### 附件保留与清理策略

- 学籍软删除时，正式附件（`status=active`）保持原有 `enrollment_id` 和 MinIO 对象，只随该段退出正常查询；
- 同一次保存中由当前操作者自己上传、尚未激活的草稿（`status=draft`）会在删除学籍时一并软删除并清理对象，
  避免残留无主文件；其他管理员、其他窗口的草稿不受影响；
- 删除学籍不得同时提交 `activate_file_ids` / `remove_file_ids`，避免误删其他段附件或激活草稿；
- 整人删除（`DELETE /admin/alumni/:id`）要求只剩一段有效学籍，且管理员有权维护全部历史学籍。删除事务一并软删除该校友的正式、草稿和待上传文件，提交后清理对象；
- 本期不提供学籍恢复、附件批量清理或硬删除接口，被删学籍的历史仍按事件发生时的归属数据域保守授权。

## 校友导入导出

| 方法 | 路径                     | 权限                            | 请求 / 响应                                                             |
| ---- | ------------------------ | ------------------------------- | ----------------------------------------------------------------------- |
| GET  | `/admin/alumni/template` | 管理员/超级管理员               | 下载 `alumni_import_template.xlsx`，无请求参数                          |
| POST | `/admin/alumni/import`   | 管理员/超级管理员，按数据域限制 | `multipart/form-data`：`file` 必填、`data_domain_id` 可选，返回导入结果 |
| GET  | `/admin/alumni/export`   | 管理员/超级管理员，按数据域限制 | 支持校友列表的筛选参数（不分页）及 `format`，返回匹配的全部学籍行       |

### 多段学籍导入（Excel / CSV）

- 支持 `.xlsx` 工作簿与 UTF-8 `.csv`；xlsx 读取第一个工作表，CSV 自动剥离 UTF-8 BOM。上传文件不超过 20 MiB，单次最多 20000 条数据（按物理行数，含空白行）；大小或行数超限返回 HTTP 400 / `40000`。
- 当前模板 17 列：姓名、培养层次、年级、班级、届数、辅导员、导师、专业、培养方式、行业、工作单位、职务、通讯地址、性别、手机号、邮箱、所属领域。使用接口下载的模板，不要改变列名/顺序。
- 一行代表**一段学籍**。每个有效行创建独立个人档案及一段初始学籍，不依据同名、同手机号或同邮箱自动归并文件内的行，也不自动挂接数据库里的既有身份。为同一校友添加学籍，请在核验身份后编辑该校友；不要把多段学籍拆成多行导入来关联身份。
- 培养层次支持中文（本科/硕士/博士）或编码（`undergraduate`/`master`/`doctor`）。历史 15 列（无培养层次/所属领域）与 16 列（含所属领域）模板仍可导入：本科生域自动推断为本科、MPA 域自动推断为硕士；学术学位研究生无法可靠区分硕/博，必须改用当前模板明确填写培养层次，对应行返回逐行错误。
- “所属领域”可填写数据域编码（推荐）、显示名称或数字 ID；单域管理员自动使用唯一授权域，显式选择 `data_domain_id` 时文件中的领域列被忽略。非法或已停用领域返回逐行错误。普通管理员不能导入未授权域。
- 去重键为“姓名 + 手机号 + 数据域 + 年级 + 班级 + 届数”，库内重复和同文件重复均计为行错误，不执行覆盖更新。
- 无敏感字段权限的管理员不能导入包含敏感值的行；脱敏导出文件（手机号为空）回灌时无法命中已有记录，可能重复建档。
- 只有表头或全部为空白行的文件返回 HTTP 400（`文件里没有可导入的数据行`）。逐行校验允许部分成功；HTTP 200 / `code=0` **不代表全部行成功**，必须检查 `success` 和 `errors`。`row` 为表格行号（表头是第 1 行）。

```bash
curl -X POST http://127.0.0.1:8080/api/v1/admin/alumni/import \
  -H 'Authorization: Bearer <access_token>' \
  -F 'file=@alumni_import_template.xlsx' \
  -F 'data_domain_id=1'
```

### 导出文件

`format=csv` 返回 CSV，其余取值或省略返回 XLSX。成功响应携带 `Content-Disposition: attachment; filename=...`，客户端按文件流/blob 处理。导出沿用查询的数据域与敏感字段限制，无权限的敏感列留空；输出会对可能触发电表格公式的值作转义。

导出平铺为**一行一段有权限且符合筛选的学籍**，列顺序与当前导入模板一致（17 列，含“培养层次”和“所属领域”）。同一校友有多段学籍时个人信息重复填充，不会丢段或串段；按人去重的总数见数据大屏口径。回灌只做新增与按学籍去重跳过，不会更新已存在记录。防公式注入加的 `'` 前缀会在导入时自动还原。已停用数据域的历史学籍可以导出编码，但回灌会被拒绝。

## 校友档案文件

以下 5 个路由**仅在对象存储启用且客户端初始化成功时注册**，未注册时返回 404。所有操作（含列表和下载）均要求管理员角色、目标学籍处于授权域内、且拥有 `alumni.files.manage`；校友本人也不能调用。

| 方法   | 路径                                                                       | 请求 / `data`                                                                                                                      |
| ------ | -------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------- |
| GET    | `/admin/alumni/:id/files`                                                  | `{ alumni_id, enrollments: [{ enrollment_id, degree_archive: [], academic_record: [] }] }`；`include_draft=true` 时包含未保存草稿 |
| POST   | `/admin/alumni/:id/enrollments/:enrollmentId/files/upload-url`             | JSON 必填 `file_type`、`original_name`、`mime_type`；返回 `{ file_id, enrollment_id, upload_url, expires_in: 900 }`               |
| POST   | `/admin/alumni/:id/enrollments/:enrollmentId/files/:fileId/confirm`        | 无请求体；返回 `{ id, alumni_id, enrollment_id, file_type, original_name, file_size, mime_type, status: "draft" }`                |
| GET    | `/admin/alumni/:id/enrollments/:enrollmentId/files/:fileId/download`       | 返回 `{ download_url, expires_in: 900, original_name }`，仅正式附件可下载                                                          |
| DELETE | `/admin/alumni/:id/enrollments/:enrollmentId/files/:fileId`                | 仅删除 `pending`/`draft` 草稿并清理对象；正式附件返回 409，需通过保存全部修改移除                                                   |

`file_type` 仅接受 `degree_archive`（学位档案）、`academic_record`（学籍档案）。允许 MIME：

| 格式      | `mime_type`                                                               |
| --------- | ------------------------------------------------------------------------- |
| PDF       | `application/pdf`                                                         |
| Word DOC  | `application/msword`                                                      |
| Word DOCX | `application/vnd.openxmlformats-officedocument.wordprocessingml.document` |
| JPG / PNG | `image/jpeg` / `image/png`                                                |

文件上传流程：

1. 针对具体学籍段申请上传地址，生成 `pending` 文件记录。
2. 对完整 `upload_url` 直接发送 HTTP PUT，body 为文件二进制（非 multipart），不要拼接 `/api/v1` 或携带平台 Bearer 令牌。
3. PUT 成功后调用 `confirm`。服务端检查对象存在、非空、实际大小不超过 50 MiB，将记录标记为 `draft`；草稿不会出现在查看页，也不能下载。
4. 在“保存全部修改”中把草稿 ID 放入对应学籍的 `activate_file_ids`，保存成功后转为 `active`；取消编辑时调用 DELETE 清理本次草稿，不能影响已有正式附件。
5. 正式附件通过 `remove_file_ids` 在保存事务中移除，对象存储在事务提交后清理。

上传地址过期需重新申请。不支持的类型返回 415 / `41500`，确认时超限返回 413 / `41300`，未上传/记录不存在返回 404 / `40401`，正式附件走草稿删除接口返回 409。

## 数据大屏

仅管理员/超级管理员可访问。普通管理员统计其全部有效授权域，超级管理员统计全域；无授权域返回 403，不支持通过参数扩大范围。

| 方法 | 路径                            | 参数 / `data`                              |
| ---- | ------------------------------- | ------------------------------------------ |
| GET  | `/admin/dashboard/overview`     | 无参数，返回总览对象                       |
| GET  | `/admin/dashboard/distribution` | 必填 `dimension`，返回 `[{ name, value }]` |

总览字段：

| 字段                      | 类型   | 说明                                                                       |
| ------------------------- | ------ | -------------------------------------------------------------------------- |
| `total_alumni`            | int64  | 范围内未删除且有效的个人档案数（按人去重，多段学籍不重复计数）             |
| `total_accounts`          | int64  | 范围内已绑定有效校友账号的个人档案数（按人去重，不含管理员）               |
| `mobile_complete_rate`    | number | 个人手机号填写率                                                           |
| `work_unit_complete_rate` | number | 个人工作单位填写率                                                         |
| `mentor_complete_rate`    | number | 至少有一段可访问学籍填写导师的个人比例                                     |

填写率为 `0`～`1` 的比例，不是百分数；总人数为零时为 `0`。分布维度接受 `grade`、`class_name`、`cohort`、`gender`、`major`、`training_mode`、`training_level`、`industry`，无效值返回 400；空值归为“未填”，按人数降序、名称升序排列。年级、班级、届数、专业、培养方式、培养层次为**学籍维度**，按人去重计数：同一人在不同年级各出现一次，但同一取值内不会重复；性别、行业为**个人维度**。各学籍维度人数相加可能大于校友总人数。例如：`GET /admin/dashboard/distribution?dimension=grade`。

## 管理员账号与授权

本节接口均**仅限超级管理员**，普通管理员即使拥有全部功能权限也不能调用。

| 方法   | 路径                             | 请求 / `data`                                                 |
| ------ | -------------------------------- | ------------------------------------------------------------- |
| GET    | `/super-admin/admins`            | `page`、`page_size`；返回管理员分页列表                       |
| POST   | `/super-admin/admins`            | 创建普通管理员，HTTP 201，返回管理员详情                      |
| GET    | `/super-admin/admins/:id`        | 返回管理员详情                                                |
| PUT    | `/super-admin/admins/:id/access` | `{ domain_ids, permissions }`，整体替换授权，返回更新后的详情 |
| DELETE | `/super-admin/admins/:id`        | 删除普通管理员，返回 `{ deleted: true }`                      |
| GET    | `/super-admin/data-domains`      | 返回有效数据域数组 `[{ id, code, name }]`                     |

创建请求：

| 字段          | 类型          | 说明                                                                     |
| ------------- | ------------- | ------------------------------------------------------------------------ |
| `account`     | string，必填  | 4～32 位，以英文字母开头，仅允许字母、数字、下划线和连字符               |
| `password`    | string，必填  | 至少 8 位；当前创建接口只校验长度，不执行修改密码接口的字母/数字组合校验 |
| `real_name`   | string / null | 可选姓名                                                                 |
| `mobile`      | string / null | 可选中国大陆手机号                                                       |
| `domain_ids`  | uint64[]      | 至少一个有效数据域 ID，不可重复                                          |
| `permissions` | string[]      | 仅允许 `alumni.sensitive.read`、`alumni.files.manage`，不可重复，可为空  |

```json
{
  "account": "example_admin",
  "password": "<至少8位密码>",
  "real_name": "示例管理员",
  "domain_ids": [1],
  "permissions": ["alumni.sensitive.read", "alumni.files.manage"]
}
```

列表项返回 `id`、`account`、`role`、`real_name`、`mobile`、`status`、`last_login_at`、`created_at`、`domains`、`permissions`；详情不含 `last_login_at`，另含 `updated_at`，不返回密码或哈希。

授权更新不是合并，必须提交完整 `domain_ids` 和 `permissions`；空权限数组会清除功能权限，数据域不可清空，不能修改超级管理员授权。删除不能针对本人或超级管理员。非法账号/手机号、重复账号、无效授权等返回 400；目标不存在返回 404。当前没有管理员基本信息修改、密码重置或启停的独立接口。

## 操作历史

只读接口，限管理员/超级管理员；当前仅查询校友档案（`alumni_profile`）与批量导入（`alumni_batch`）记录，不是全部系统日志或档案文件操作日志。普通管理员仅能查看授权数据域相关记录（批量导入按涉及域是否有交集判定），越域详情返回 404。没有修改、删除历史或恢复旧版本接口。

学籍事件（新增、修改、培养类别更正、独立删除）记录具体学籍 ID 与标签，并在 `data_domain_ids` 中声明事件发生时的归属：

- 培养类别更正事件在 `detail.data_domain_ids` 中声明**目标（新）类别**，并在 `detail.required_data_domain_ids` 中声明原类别与目标类别；只有**同时拥有两侧类别权限**的管理员才能读取，单一侧管理员（无论原类别还是目标类别）都看不到该事件，避免泄露另一类别的字段旧值。更正后学籍按新类别授权，原类别管理员不再看到该学籍的后续事件；
- 学籍删除事件保留删除时所属类别，删除后仍按该类别授权；隐藏学籍的数量、名称和文件名不会出现在历史里；
- 删除已不可访问的校友后，管理员列表与详情不再展示该记录，历史仍由超级管理员按原归属域追溯。

| 方法 | 路径                          | `data`                                     |
| ---- | ----------------------------- | ------------------------------------------ |
| GET  | `/admin/audit/operations`     | 分页操作记录，不含字段差异明细             |
| GET  | `/admin/audit/operations/:id` | 单条记录及字段差异、批量导入明细（如适用）；可选 `target_id` 限定校友档案 |

列表查询参数：

| 参数                     | 类型   | 说明                                                              |
| ------------------------ | ------ | ----------------------------------------------------------------- |
| `page`、`page_size`      | int    | 通用分页                                                          |
| `start_date`、`end_date` | string | 兼容参数：`YYYY-MM-DD`，包含起止日期（按 UTC 日边界处理），格式错误返回 400 |
| `start_at`、`end_at` | string | RFC3339 瞬时，`end_at` 不含；Web 端按浏览器本地日期换算（开始日 00:00 到结束日次日 00:00），格式错误返回 400 |
| `management_scope`       | string | 管理范围名称精确匹配，例如“本科生”；不会扩大当前用户授权范围      |
| `action`                 | string | 操作类型，例如 `create`、`update`、`delete`、`import`             |
| `target_id`              | uint64 | 筛选指定校友的操作记录，含关联的批量导入事件                      |

记录包含 `id`、`created_at`、`operator`、`operator_role`、`operator_role_label`、可选 `target_id`、`target_type`、`target_name`、可选 `target_meta`、`management_scope`、`action`、`source`、可选 `reason`、`status`。列表只返回上述字段与关联展示信息，不返回 `changes`、`batch_created_alumni` 等明细。`created_at` 是 UTC 瞬时，Web 端按浏览器本地时区展示；日期筛选优先使用 `start_at`/`end_at`，保证筛选区间与列表展示为同一时区口径。

列表查询按 `created_at DESC, id DESC` 排序，并依赖 `operation_logs` 上的复合索引 `idx_logs_created_id (created_at, id)`（由迁移 `011_add_audit_log_sort_index.sql` 创建）。这不是单纯的性能优化：`operation_logs.detail` 是 JSON 列，批量导入审计的明细可达数百 KB，而 MySQL 的 filesort 会在排序前物化包含被引用列的整行——只要查询引用了 `detail`（即使只取一个标量），多行叠加后就可能超过 `sort_buffer_size`（默认 256KB）而报 `1038 Out of sort memory`，导致列表接口返回 500。让排序走索引的反向扫描可以彻底避免 filesort，单条审计记录的 `detail` 体积因此不再影响列表查询。索引缺失时查询会降级为普通执行计划（并产生告警）而不是直接报错。

详情中的 `changes` 每项为 `{ field_name, field_label, old_value, new_value, current_value?, sensitive? }`。敏感字段的历史差异只返回“未填写/首次填写/已修改”等安全状态，**即使拥有敏感权限也不返回历史原值**。全局批量导入详情另有 `batch_created_alumni`、`batch_import_fields`、`batch_hidden_sensitive_count`。单条审计最多保存前 200 条字段快照，超出时返回真实创建总数 `batch_created_alumni_total` 并置 `batch_created_alumni_truncated: true`。有 `alumni.sensitive.read` 时，允许从当前可访问档案补充敏感字段的**当前值**。

新批次在审计 JSON 中保存全部成功档案的 ID 和导入时的数据域，关联大小随成功行数线性增长。旧批次按实际留存的快照 ID 关联。缺少档案 ID 的旧记录无法关联。

带 `target_id` 的批次详情在所有权限等级下只返回该校友的导入事件及留存的公开快照。普通管理员须有该档案导入时的数据域权限，档案当前须有效，且至少一段有效学籍须在授权范围内。旧批次缺少逐人数据域时，普通管理员须拥有该批次声明的全部数据域。批次自身也缺少数据域时，仅超级管理员可查到有档案关联的事件。档案无关联或超出授权范围时返回 404。

```bash
curl 'http://127.0.0.1:8080/api/v1/admin/audit/operations?page=1&page_size=20&start_date=2026-01-01&end_date=2026-01-31' \
  -H 'Authorization: Bearer <access_token>'
```

## 院史共编

### 词条阅读与维护

| 方法 | 路径                   | 权限                       | 说明                                                                    |
| ---- | ---------------------- | -------------------------- | ----------------------------------------------------------------------- |
| GET  | `/history/entries`     | 登录用户                   | 查询已发布词条，支持 `keyword`（标题/简介/正文模糊匹配）                |
| GET  | `/history/entries/:id` | 登录用户                   | 已发布词条详情                                                          |
| PUT  | `/history/entries/:id` | 数据域内管理员或超级管理员 | 直接编辑已发布词条（`title`、`content`、`source_note`），不进入审核流程 |

### 词条删除

| 方法   | 路径                                     | 权限                                     | 说明                                                                                             |
| ------ | ---------------------------------------- | ---------------------------------------- | ------------------------------------------------------------------------------------------------ |
| DELETE | `/history/entries/:id`                   | 仅超级管理员                             | 直接删除（软删除），同时将该词条待审删除申请标记为已同意                                         |
| POST   | `/history/entries/:id/deletion-requests` | 数据域内管理员或超级管理员               | 提交删除申请，`reason` 必填、最多 2000 字；同一词条存在待审申请时不可重复提交                    |
| GET    | `/history/deletion-requests/me`          | 管理员或超级管理员                       | 本人全部删除申请及审核结果                                                                       |
| GET    | `/history/deletion-requests`             | 管理员或超级管理员                       | 待审队列：普通管理员仅见同数据域其他管理员的申请；超级管理员可见全部                             |
| POST   | `/history/deletion-requests/:id/review`  | 同数据域其他管理员或超级管理员（可自审） | `action` 为 `approve` 或 `reject`；驳回必须填写 `review_comment`（最多 2000 字）；同意执行软删除 |

删除均为软删除：词条、版本、历史投稿和附件记录保留，原投稿人仍可查看本人投稿正文与附件；已删除词条不会再出现在列表、搜索和详情中，也不能被后续投稿审核复活。

### 投稿

| 方法   | 路径                                | 权限                                     | 说明                                                                  |
| ------ | ----------------------------------- | ---------------------------------------- | --------------------------------------------------------------------- |
| GET    | `/history/contributions/me`         | 校友、管理员或超级管理员                 | 本人全部投稿                                                          |
| GET    | `/history/contributions/:id`        | 投稿作者本人（管理员作者限本人数据域内） | 投稿详情；其他管理员审核请用 `/history/reviews` 系列接口              |
| POST   | `/history/contributions`            | 校友、管理员或超级管理员                 | 新建词条或补充修改；管理员投稿必须指定本人数据域内的 `data_domain_id` |
| PUT    | `/history/contributions/:id`        | 投稿作者本人                             | 编辑本人草稿或退回状态的投稿                                          |
| DELETE | `/history/contributions/:id`        | 投稿作者本人                             | 删除本人草稿                                                          |
| POST   | `/history/contributions/:id/submit` | 投稿作者本人                             | 提交审核，审核以最新内容为准                                          |

### 投稿附件

| 方法   | 路径                                                            | 权限                         | 说明                                                                                                                   |
| ------ | --------------------------------------------------------------- | ---------------------------- | ---------------------------------------------------------------------------------------------------------------------- |
| POST   | `/history/contributions/:id/attachments/upload-url`             | 投稿作者本人                 | 申请附件直传地址，类型限 JPG/PNG/WebP/PDF，单个 ≤10 MB，每篇 ≤6 个                                                     |
| POST   | `/history/contributions/:id/attachments/:attachmentId/confirm`  | 投稿作者本人                 | 确认上传完成                                                                                                           |
| GET    | `/history/contributions/:id/attachments`                        | 投稿作者本人或数据域内管理员 | 附件列表                                                                                                               |
| PUT    | `/history/contributions/:id/attachments/:attachmentId`          | 投稿作者本人                 | 更新附件说明                                                                                                           |
| DELETE | `/history/contributions/:id/attachments/:attachmentId`          | 投稿作者本人                 | 移除附件                                                                                                               |
| GET    | `/history/contributions/:id/attachments/:attachmentId/download` | 投稿作者本人或数据域内管理员 | 获取附件下载地址（已通过附件对全部登录用户开放；管理员须在投稿所属数据域内，无数据域的投稿仅作者本人可下载未通过附件） |

### 投稿审核

| 方法 | 路径                               | 权限                       | 说明                                                                                          |
| ---- | ---------------------------------- | -------------------------- | --------------------------------------------------------------------------------------------- |
| GET  | `/history/reviews`                 | 管理员或超级管理员         | 待审投稿队列，按管理员数据域过滤                                                              |
| GET  | `/history/reviews/:id/attachments` | 数据域内管理员或超级管理员 | 待审投稿的附件列表（可下载）                                                                  |
| POST | `/history/reviews/:id`             | 数据域内管理员或超级管理员 | 处理方式 `approve` / `return` / `reject`；退回与驳回必须填写 `review_comment`（最多 5000 字） |

删除申请的审核流程与操作入口见[平台使用说明](平台使用说明.md)第 5 章。
