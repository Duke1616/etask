---
name: ansible-playbook-guide
description: Ansible Playbook 目录调研、FQCN 模块规范与凭据安全指引
when_to_use: 编写、修改或审阅 Ansible Playbook、Role、Inventory 及 ansible.cfg 时
---

# Ansible 项目开发规范

在修改或新增任何 Ansible 自动化内容前，优先理解现有项目结构，确保生成的 Playbook 具备幂等性、可维护性与凭据安全性。

## 一、 调研顺序

1. 读取根目录 `ansible.cfg` 与入口 Playbook（如 `site.yml`、`main.yml`）。
2. 检查目标 `inventory`（分组命名、主机变量）及对应 `roles/<role>/`。
3. 在修改某个 Role 时，优先阅读其 `tasks/main.yml`、`defaults/main.yml` 与 `handlers/main.yml`。

---

## 二、 编写标准

### 1. 强制使用 FQCN（完整限定模块名）

```yaml
# ✅ 推荐：使用完整限定名，避免集合冲突
- name: Render nginx configuration
  ansible.builtin.template:
    src: nginx.conf.j2
    dest: /etc/nginx/nginx.conf
    mode: "0644"
  notify: Reload nginx

# ❌ 避免：使用未限定的短模块名
- name: Render nginx configuration
  template:
    src: nginx.conf.j2
    dest: /etc/nginx/nginx.conf
```

### 2. 凭据安全红线

* **严禁硬编码**：绝对不能在 Playbook、vars 或 defaults 中写入明文密码、SSH 私钥或 API Token。
* **标准引用方式**：统一使用 `credential_ref` 或 `etask_credential_ref` 引用平台托管凭据。

### 3. 幂等性与变更控制

* 优先使用声明式模块（`ansible.builtin.file`、`ansible.builtin.lineinfile`、`ansible.builtin.systemd`）。
* 如必须使用 `ansible.builtin.shell` / `command`，应补充 `creates`、`removes` 或 `changed_when` 控制变更状态。
