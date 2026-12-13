---
name: etask-script-migration
description: etask 新版脚本运行契约与旧脚本迁移规范
when_to_use: 将使用 $1/$2、sys.argv 或旧环境变量的 Shell/Python 脚本迁移到 etask 新协议时使用
---

# etask 脚本运行契约与迁移指南

1. **输入参数与变量读取**
   - Shell：从 `$ETASK_ARGS_FILE` 读取参数 JSON；环境变量已自动注入，也可 `source "$ETASK_SHELL_ENV_FILE"`。
   - Python：从 `os.environ["ETASK_ARGS_FILE"]` 与 `os.environ["ETASK_VARIABLES_FILE"]` 读取 JSON（变量列表元素含 `key`、`value` 字段）。
   - 严禁继续依赖位置参数 `$1`/`$2` 或 `sys.argv[1]`/`sys.argv[2]`。

2. **公共与租户依赖**
   - SYSTEM 层 Python 公共库统一使用 `etask` 命名空间导入；Shell 公共库位于 `$ETASK_SYSTEM_ROOT`。
   - 租户制品库使用具名命名空间或 `$ETASK_DEPENDENCIES_ROOT`。

3. **结构化结果输出**
   - 必须通过 `EWORK_RESULT_FD` 封装输出结构化结果，避免仅靠 stdout 文本正则解析。
   - 迁移时保留原有业务校验、重试与异常处理逻辑，不得改变原有成功/失败判定语义。
