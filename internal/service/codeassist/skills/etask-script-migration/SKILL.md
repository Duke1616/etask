---
name: etask-script-migration
description: 将旧版 Shell/Python 脚本迁移到 etask 新版参数、依赖与结果协议
when_to_use: 脚本仍在使用 $1/$2、sys.argv 或 stdout 解析时
---

# etask 脚本迁移规范

将基于传统命令行参数或标准输出正则的旧脚本，平滑迁移到 `etask` 运行时契约，同时**严格保持原有业务逻辑、校验条件和异常退出语义不变**。

## 一、 迁移步骤

1. **识别旧协议**：检查脚本中是否出现 `$1`/`$2`、`sys.argv`、硬编码环境变量或直接 `print` JSON。
2. **替换输入读取**：改为从运行时注入的文件路径读取参数与变量。
3. **对齐依赖命名空间**：将公共依赖与租户依赖切换为标准导入方式。
4. **接入结构化结果**：通过 `EWORK_RESULT_FD` 输出终态结果，不再依赖 `stdout` 文本解析。

---

## 二、 新旧写法对照

### 1. Shell 脚本

```bash
#!/usr/bin/env bash
set -euo pipefail

# 加载系统注入的 Runner 环境变量（可选）
if [[ -n "${ETASK_SHELL_ENV_FILE:-}" && -f "$ETASK_SHELL_ENV_FILE" ]]; then
  source "$ETASK_SHELL_ENV_FILE"
fi

# 从 JSON 文件读取任务入参（替代旧的 $1 / $2）
ARGS_JSON=$(cat "$ETASK_ARGS_FILE")

# 公共库与租户库根目录
# $ETASK_SYSTEM_ROOT        -> SYSTEM 层公共脚本
# $ETASK_DEPENDENCIES_ROOT  -> 租户级制品依赖

# 通过 EWORK_RESULT_FD 输出结构化结果
if [[ -n "${EWORK_RESULT_FD:-}" ]]; then
  printf '{"status":"success"}\n' >&"$EWORK_RESULT_FD"
fi
```

### 2. Python 脚本

```python
import json
import os

# 1. 读取任务入参（替代 sys.argv[1:]）
with open(os.environ["ETASK_ARGS_FILE"], "r", encoding="utf-8") as f:
    args = json.load(f)

# 2. 读取 Runner 变量（每项格式为 {"key": "...", "value": "..."}）
with open(os.environ["ETASK_VARIABLES_FILE"], "r", encoding="utf-8") as f:
    variables = {item["key"]: item["value"] for item in json.load(f)}

# 3. 依赖导入约定
# - SYSTEM 公共库：from etask import ...
# - 租户制品库：使用具名命名空间或 os.environ["ETASK_DEPENDENCIES_ROOT"]

# 4. 结构化结果输出
result_fd = os.environ.get("EWORK_RESULT_FD")
if result_fd:
    with os.fdopen(int(result_fd), "w", encoding="utf-8", closefd=False) as out:
        out.write(json.dumps({"ok": True}, ensure_ascii=False) + "\n")
```

---

## 三、 自检清单

- 是否已彻底移除 `$1`/`$2` 和 `sys.argv`？
- 是否保持了原有的异常退出码（非零退出）与错误提示？
- 候选变更是否包含完整文件内容（`propose_changeset` 要求完整文件）？
