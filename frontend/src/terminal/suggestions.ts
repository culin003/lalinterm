// 常用 Linux 命令提示的数据源与纯匹配逻辑。
// 输入以 sudo 开头时，跳过 sudo 及其参数后按后面的命令过滤，
// 插入提示时保留 sudo 前缀。

export interface CommandSuggestion {
  command: string
  description: string
}

export const linuxCommands: readonly CommandSuggestion[] = [
  // 文件与目录
  { command: 'ls', description: '列出文件' },
  { command: 'ls -la', description: '列出全部文件（含隐藏）' },
  { command: 'cd ..', description: '返回上级目录' },
  { command: 'cd ~', description: '回到主目录' },
  { command: 'pwd', description: '显示当前目录' },
  { command: 'mkdir -p', description: '创建多级目录' },
  { command: 'touch', description: '创建空文件或更新时间' },
  { command: 'cp -r', description: '递归复制目录' },
  { command: 'mv', description: '移动或重命名' },
  { command: 'rm -i', description: '逐个确认后删除' },
  { command: 'ln -s', description: '创建软链接' },
  { command: 'find . -name', description: '按名称查找文件' },
  { command: 'locate', description: '按索引查找文件' },
  { command: 'stat', description: '查看文件详细信息' },
  { command: 'tree -L 2', description: '树状显示目录' },
  { command: 'du -sh', description: '查看目录大小' },
  { command: 'df -h', description: '查看磁盘空间' },
  { command: 'df -i', description: '查看 inode 使用量' },
  { command: 'realpath', description: '显示绝对路径' },

  // 文本处理
  { command: 'cat', description: '查看文件内容' },
  { command: 'less', description: '分页查看文件' },
  { command: 'head -n 20', description: '查看前 20 行' },
  { command: 'tail -f', description: '实时跟踪文件末尾' },
  { command: 'tail -n 100', description: '查看末 100 行' },
  { command: 'grep -rn', description: '递归搜索文本' },
  { command: 'grep -i', description: '忽略大小写搜索' },
  { command: 'sed -i', description: '原地替换文本' },
  { command: "awk '{print $1}'", description: '按列提取文本' },
  { command: 'cut -d: -f1', description: '按分隔符截取字段' },
  { command: 'sort', description: '排序文本' },
  { command: 'uniq -c', description: '统计重复行' },
  { command: 'wc -l', description: '统计行数' },
  { command: 'xargs', description: '把输入转为命令参数' },
  { command: 'diff -u', description: '比较文件差异' },
  { command: 'tee', description: '同时写屏幕和文件' },

  // 进程与资源
  { command: 'ps -ef', description: '查看全部进程' },
  { command: 'ps aux', description: '查看进程资源占用' },
  { command: 'top', description: '查看实时资源占用' },
  { command: 'htop', description: '交互式资源监控' },
  { command: 'free -h', description: '查看内存使用量' },
  { command: 'uptime', description: '查看负载与运行时间' },
  { command: 'vmstat 1', description: '查看系统整体状态' },
  { command: 'iostat -x 1', description: '查看磁盘 IO' },
  { command: 'lsof -i', description: '查看进程打开的网络连接' },
  { command: 'pgrep -f', description: '按名称查找进程号' },
  { command: 'pkill -f', description: '按名称结束进程' },
  { command: 'kill -9', description: '强制结束进程' },
  { command: 'killall', description: '按名称结束全部进程' },
  { command: 'strace -p', description: '跟踪进程系统调用' },
  { command: 'dmesg -T', description: '查看内核日志' },
  { command: 'nproc', description: '查看 CPU 核数' },

  // 服务与日志（systemd）
  { command: 'systemctl status', description: '查看服务状态' },
  { command: 'systemctl restart', description: '重启服务' },
  { command: 'systemctl start', description: '启动服务' },
  { command: 'systemctl stop', description: '停止服务' },
  { command: 'systemctl enable', description: '设置开机自启' },
  { command: 'systemctl disable', description: '取消开机自启' },
  { command: 'systemctl daemon-reload', description: '重载 systemd 配置' },
  { command: 'systemctl list-units', description: '列出运行中的单元' },
  { command: 'systemctl list-unit-files', description: '列出全部单元' },
  { command: 'systemctl is-active', description: '检查服务是否运行' },
  { command: 'journalctl -u', description: '查看指定服务日志' },
  { command: 'journalctl -f', description: '实时跟踪系统日志' },
  { command: 'journalctl -xe', description: '查看最近错误日志' },
  { command: 'service status', description: '查看服务状态（SysV）' },
  { command: 'chkconfig --list', description: '列出服务启动配置' },

  // 用户与权限
  { command: 'sudo', description: '以管理员权限执行' },
  { command: 'sudo -i', description: '切换到 root shell' },
  { command: 'sudo -l', description: '列出可用 sudo 权限' },
  { command: 'sudo !!', description: '重复上一条命令并提权' },
  { command: 'su -', description: '切换到 root 并加载环境' },
  { command: 'passwd', description: '修改用户密码' },
  { command: 'useradd', description: '创建用户' },
  { command: 'userdel', description: '删除用户' },
  { command: 'usermod', description: '修改用户属性' },
  { command: 'groupadd', description: '创建用户组' },
  { command: 'chown -R', description: '递归修改所有者' },
  { command: 'chmod +x', description: '添加可执行权限' },
  { command: 'chmod 755', description: '设置常见权限' },
  { command: 'visudo', description: '安全编辑 sudoers' },
  { command: 'whoami', description: '显示当前用户' },
  { command: 'id', description: '查看用户与组信息' },
  { command: 'last', description: '查看登录历史' },

  // 网络
  { command: 'ip addr', description: '查看网卡地址' },
  { command: 'ip route', description: '查看路由表' },
  { command: 'ping', description: '测试网络连通性' },
  { command: 'traceroute', description: '追踪网络路径' },
  { command: 'dig', description: '查询 DNS' },
  { command: 'nslookup', description: '查询域名解析' },
  { command: 'ss -tulnp', description: '查看监听端口与进程' },
  { command: 'netstat -tulnp', description: '查看监听端口（旧工具）' },
  { command: 'tcpdump -i', description: '抓包分析网络' },
  { command: 'iptables -L -n', description: '查看防火墙规则' },
  { command: 'firewall-cmd --list-all', description: '查看 firewalld 配置' },
  { command: 'curl -I', description: '查看 HTTP 响应头' },
  { command: 'wget', description: '下载文件' },
  { command: 'ssh user@host', description: '远程登录' },
  { command: 'scp', description: '远程复制文件' },
  { command: 'rsync -avz', description: '同步目录（保留权限）' },
  { command: 'ssh-keygen', description: '生成 SSH 密钥' },
  { command: 'nc -lvp', description: '监听端口测试连通性' },

  // 归档与压缩
  { command: 'tar -xzf', description: '解压 tar.gz' },
  { command: 'tar -czf', description: '打包为 tar.gz' },
  { command: 'unzip', description: '解压 zip' },
  { command: 'zip -r', description: '压缩为 zip' },
  { command: 'gzip', description: '压缩文件' },

  // 计划任务与时间
  { command: 'crontab -l', description: '列出定时任务' },
  { command: 'crontab -e', description: '编辑定时任务' },
  { command: 'watch -n 1', description: '定时重复执行命令' },
  { command: 'date', description: '查看或设置时间' },
  { command: 'timedatectl', description: '查看系统时间配置' },

  // 系统与硬件
  { command: 'uname -a', description: '查看内核与系统信息' },
  { command: 'hostname', description: '查看主机名' },
  { command: 'hostnamectl', description: '查看或修改主机信息' },
  { command: 'lsblk', description: '列出块设备' },
  { command: 'fdisk -l', description: '查看磁盘分区' },
  { command: 'mount', description: '查看或挂载文件系统' },
  { command: 'lsmod', description: '列出已加载内核模块' },
  { command: 'sysctl -a', description: '查看内核参数' },
  { command: 'reboot', description: '重启系统' },
  { command: 'shutdown -h now', description: '立即关机' },

  // Git / 容器
  { command: 'git status', description: '查看仓库状态' },
  { command: 'git log --oneline', description: '查看提交记录' },
  { command: 'git pull', description: '拉取远程更新' },
  { command: 'git diff', description: '查看改动差异' },
  { command: 'docker ps', description: '查看运行中的容器' },
  { command: 'docker logs -f', description: '实时查看容器日志' },
  { command: 'docker exec -it', description: '进入容器' },
  { command: 'kubectl get pods', description: '查看 Kubernetes Pod' },
  { command: 'kubectl logs', description: '查看 Pod 日志' },

  { command: 'history', description: '查看命令历史' },
  { command: 'history | grep', description: '搜索历史命令' },
  { command: 'clear', description: '清屏' },
  { command: 'exit', description: '退出登录' },
]

// 输入 sudo 后还没开始输入命令时给出的常用运维命令。
const sudoDefaults: readonly CommandSuggestion[] = [
  { command: 'systemctl status', description: '查看服务状态' },
  { command: 'systemctl restart', description: '重启服务' },
  { command: 'systemctl stop', description: '停止服务' },
  { command: 'journalctl -u', description: '查看服务日志' },
  { command: 'tail -f', description: '实时查看日志' },
  { command: 'ss -tulnp', description: '查看监听端口' },
  { command: 'ps -ef', description: '查看进程' },
]

// sudo 及其参数不会被当作命令前缀，返回需要保留的前缀与真正的命令部分。
export function stripSudo(input: string): { prefix: string; command: string } {
  const leading = /^\s*/.exec(input)?.[0] ?? ''
  if (!/^sudo\b/i.test(input.slice(leading.length))) return { prefix: '', command: input }

  let index = leading.length + 4 // 跳过 sudo 四个字符
  if (!/^\s/.test(input.slice(index))) return { prefix: '', command: input }

  const takesValue = new Set([
    '-u',
    '--user',
    '-g',
    '--group',
    '-C',
    '--close-from',
    '-p',
    '--prompt',
    '-h',
    '--host',
  ])

  for (;;) {
    const spaces = /^\s+/.exec(input.slice(index))
    if (!spaces) break
    index += spaces[0].length
    const token = /^\S+/.exec(input.slice(index))
    if (!token) break
    if (!token[0].startsWith('-')) break
    index += token[0].length
    if (takesValue.has(token[0])) {
      const moreSpaces = /^\s+/.exec(input.slice(index))
      if (!moreSpaces) break
      index += moreSpaces[0].length
      const value = /^\S+/.exec(input.slice(index))
      if (!value) break
      index += value[0].length
    }
  }

  return { prefix: input.slice(0, index), command: input.slice(index) }
}

// 只取第一个词用于匹配，参数和后续路径不影响提示。
function firstWord(value: string): string {
  return value.trimStart().split(/\s+/)[0]?.toLowerCase() ?? ''
}

// 根据当前输入的第一个词过滤常用命令：优先前缀匹配，其次包含匹配。
export function suggestCommands(input: string, limit = 7): CommandSuggestion[] {
  const stripped = stripSudo(input)
  const commandText = stripped.command.trimStart()
  const needle = firstWord(commandText)
  if (limit <= 0) return []
  // 只输入 sudo（含参数）时给出常见运维命令；普通空行不显示提示。
  if (!needle) return stripped.prefix ? sudoDefaults.slice(0, limit) : []
  // 已输入空格说明进入参数阶段，不再提示。
  if (/\s/.test(commandText)) return []

  const prefixMatches: CommandSuggestion[] = []
  const substringMatches: CommandSuggestion[] = []
  const seen = new Set<string>()

  for (const item of linuxCommands) {
    if (firstWord(item.command).startsWith(needle)) {
      prefixMatches.push(item)
      seen.add(item.command)
    }
  }
  for (const item of linuxCommands) {
    if (prefixMatches.length + substringMatches.length >= limit) break
    if (seen.has(item.command)) continue
    if (firstWord(item.command).includes(needle)) {
      substringMatches.push(item)
      seen.add(item.command)
    }
  }

  return [...prefixMatches, ...substringMatches].slice(0, limit)
}

// 判断当前行是否只有 sudo 及其参数（此时空格还没进入命令名阶段）。
export function isSudoOnlyInput(input: string): boolean {
  const tokens = input.trim().split(/\s+/).filter(Boolean)
  if (!/^sudo$/i.test(tokens[0] ?? '')) return false

  const takesValue = new Set([
    '-u',
    '--user',
    '-g',
    '--group',
    '-C',
    '--close-from',
    '-p',
    '--prompt',
    '-h',
    '--host',
  ])
  for (let index = 1; index < tokens.length; index += 1) {
    const token = tokens[index] ?? ''
    if (!token.startsWith('-')) return false
    if (takesValue.has(token)) index += 1 // 跳过 -u root 这类参数值
  }
  return true
}

// 在提示列表中循环移动高亮位置；delta 为 +1/-1。
export function moveSuggestionIndex(index: number, delta: number, length: number): number {
  if (length <= 0) return 0
  return (((index + delta) % length) + length) % length
}
