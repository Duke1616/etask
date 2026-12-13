---
name: ansible-playbook-guide
description: Ansible Playbook 项目结构、FQCN 与凭据安全规范
when_to_use: 编写、修改或审阅 Ansible Playbook、Role、Inventory 及 ansible.cfg 时使用
---

# Ansible 项目开发与安全规范

1. **项目调研顺序**
   - 优先定位并读取 `ansible.cfg`、入口 Playbook（如 `site.yml`）、inventory 及相关 Role 的 `tasks/main.yml`、`defaults/main.yml`。

2. **编写规范**
   - 所有模块必须使用完整限定名 FQCN（如 `ansible.builtin.copy`、`ansible.builtin.template`、`ansible.builtin.systemd`）。
   - 保持现有目录层级、Role 拆分粒度与变量命名风格一致，确保 task 具备幂等性。

3. **凭据安全红线**
   - 严禁在任何 Playbook、vars 或配置文件中硬编码密码、Token、私钥明文。
   - 敏感凭据统一使用 `credential_ref` 或 `etask_credential_ref` 引用。
