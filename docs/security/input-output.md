# 输入校验与输出泄露

> 参数校验的完整规则见 [`../code/api-validation.md`](../code/api-validation.md)，
> 本文只讲**安全相关**的部分。

## 输入

### SQL

- **全部参数化**。`fmt.Sprintf` 只允许拼**字面量常量**（表名、列名），
  任何来自请求的值一律走 `?` 绑定。
- IN 查询用 `sqlx.In`，不要自己拼逗号。
- 表名/列名如果必须动态选择，只能在**代码内的固定集合**里选（如 `isDraft` 二选一，以博客系统的文章表为例），
  绝不能由入参决定。

```go
// ✅ 表名是常量二选一，值走绑定参数
table, keyCol := "post", "id"
if isDraft {
    table, keyCol = "post_draft", "post_id"
}
sql := fmt.Sprintf("UPDATE %s SET pin_level = ? WHERE %s = ? AND deleted = 0", table, keyCol)
db.ExecContext(ctx, sql, pinLevel, postID)
```

### 边界

- **数量上限**：批量入参默认 100、不超过 500，超限**拒绝**而非静默截断。
  静默截断会让调用方以为全处理了 —— 这既是性能问题也是正确性问题。
- **长度上限**：字符串字段必须有，防止超长入参撑爆存储或日志。
- **不信任前端**：前端有的每一项校验后端必须重来一遍。

## 输出

### 错误信息：明确，但不泄露内部结构

要说清楚"哪个参数不合法、期望是什么"，但不要带出：

- SQL 语句、表结构
- 堆栈信息
- 内部服务名 / 内网地址
- **收到的凭证**（见 [secrets.md](secrets.md)）

```go
// ✅ 明确又不泄露
"invalid pin_level:\"top\", only \"high\"/\"normal\"/\"none\" allowed (case sensitive)"

// ❌ 泄露内部结构
"query post failed: Error 1146: Table 'blogdb.post_draft' doesn't exist"
```

**注意框架的默认行为**：有的框架会把普通错误在生产环境统一替换成一句通用文案，泄露风险低、但**可诊断性差**。用自定义错误类型（如 `&APIError{Code, Message}`）
自己控制对外文案时，就要自己把握这个度 —— 明确到能定位，但不带内部细节。

### 响应体

- 不返回用不到的字段，尤其是从 DB 整行捞出来直接透传的场景。
- 涉及用户数据时确认字段可见性边界（谁能看到谁的数据）。

### 日志

- 业务主键要打（便于排查），**凭证、密码、完整请求体不许打**。
- 日志长度要与入参规模解耦：id 列表截断（前 N 个 + 剩余条数），循环内不逐条打。
