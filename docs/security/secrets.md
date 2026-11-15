# 凭证与敏感信息

## 🔴 token / 密钥绝对不能进日志

这条最容易在"以为已经规避了"的情况下踩中。下面两种形态都来自**框架或中间件的日志行为**，光看自己的代码看不出来。

### 坑一：放 query string —— 每次请求都进日志

不少 HTTP 框架或中间件在出错（或在非产线环境每次请求）时会记录完整请求 URI，**path + query 整条落盘**：

```
// 伪代码
on_error:            log(request_id, request.uri, err)        // 任何报错都记
if env != prod:      log(request_id, request.uri, response)   // 非产线每次都记
```

落盘的日志形如：

```
<reqid> /v1/<internal-svc>/<action>?token=<明文>&id=<...> response: [...]
```

**注意产线更隐蔽**：常规记录可能被环境开关挡住，但出错时的记录往往没有环境门控 ——
产线上只要报一次错，token 就可能永久留在日志里。

### 坑二：换成自定义 header ≠ 安全

以为挪到 header 就完了，实际 access log 往往也会在某些条件下（如请求失败、开启调试）记录 header，
而**脱敏通常是名单制的**：只覆盖 `Authorization`、`Cookie` 等少数约定的 header。

自定义的 `X-Xxx-Token` 不在脱敏名单里 → 一旦触发记录条件，就明文写进 access log。
原则：**先查清你的框架在什么条件下记 header、脱敏名单是什么**，再决定凭证放哪；
不确定就按「会被记录」处理。

### 结论

| 做法 | 结果 |
|---|---|
| 放 query string | ❌ 报错必泄，产线也泄 |
| 放自定义 header（`X-Xxx-Token`） | ❌ 不在脱敏名单，报错必泄 |
| **放框架脱敏名单里的标准 header（如 `Authorization`）** | ✅ 落日志时被脱敏 |
| 配置中心 / KV 下发 | ✅ 代码里不留常量，但仍要保证不进日志 |

**自查方法：不要相信"我没打这个字段"——去读框架的日志实现和脱敏名单，确认它不会替你打。**

## 硬编码 token 的取舍

写死在代码里是可以接受的选择，但要清楚代价，别自欺：

- **仓库读权限 = 调用权限**。范围远大于"运维同学"，而这类接口往往能直接改线上数据。
- **轮换必须发版**，没有热撤销手段。这恰好撞在"能否不发版把问题处理掉"这条判据上。
- 明文长随机串大概率会被代码托管平台的 secret scanning 报出来。

可接受的前提：服务不对外网暴露 + 使用频率极低 + token 挡的是**误调用**而非真实攻击。
不满足其中任何一条，就该走配置中心。

## token 本身的强度

- **不要带语义**。`<公司>-<模块>-<年份>` 这种，接口路径一旦被看到就能猜出来，等于没有。
- 用 `secrets.token_hex(32)` 之类生成**无意义随机串**，长度 ≥32（推荐 64 位 hex）。
- 单测里可以钉住这一点：长度下限 + 不含可推测词 + 字符集是十六进制。

## 其它

- **错误信息里不要回显收到的凭证** —— 错误会被框架 `logger.Errorf` 记进日志。
  只说"token 无效，请放在 X 里"，不要说"你传的是 Y"。
- 恒定时间比较（`subtle.ConstantTimeCompare`）：token 已经硬编码在仓库里时，
  这层防护没有实际意义，属过度设计；走配置中心的场景才值得加。
- 凭证文件权限落 `600`。注意 Go 的 `os.WriteFile` 的 `mode` **只在创建文件时生效**，
  文件已存在时不改权限，要显式 `chmod`。

## SQL 日志不要打 args

DAO 层常见写法是把生成的 SQL 连同参数一起打日志，方便排查：

```go
// 别这么写
logger.Infof("%s BatchCreateXxx sqlStr: %s, args: %s", reqID, sqlStr, mustMarshal(args))
```

问题是**参数里可能有敏感业务值**。例如一张通用 key-value 配置表的 `value` 列，
若某类 key 存的是第三方集成的 API 密钥 —— 每次写入都会把密钥明文打进日志。

**Error 路径比 Info 更要紧。** 失败日志更容易被采集、告警、转发到外部日志系统，
泄露面比 Info 大；而这条恰恰最容易漏 —— 改完 Info 那行很容易忘了下面还有一处
`fmt.Errorf("... args: %s: %w", ..., err)`。

改法：只打**表名 + 行数 + 一个能定位的唯一键**，需要具体值时按唯一键回查库。

```go
logger.Infof("%s BatchCreateXxx table: %s, rows: %d", reqID, tableName, len(records))
return fmt.Errorf("batch insert, table: %s, rows: %d, first_id: %d: %w",
    tableName, len(records), records[0].ID, err)
```

判断依据不是「这个字段现在敏不敏感」，而是**这一列将来会不会装敏感值**。
通用的 JSON / map 类列（`extra`、`value`、`payload`）默认都按会装处理。
