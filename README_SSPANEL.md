# V2bX SSPanel 对接版本

这是专门为 SSPanel-UIM 面板定制的 V2bX 版本，支持完整的 VLESS Reality 节点对接。

## 🚀 特性

- ✅ **完全兼容 SSPanel-UIM** - 无需修改面板代码
- ✅ **VLESS Reality 支持** - 完整支持 Reality 协议
- ✅ **多内核支持** - 支持 Xray、Sing-box、Hysteria2
- ✅ **自动配置解析** - 自动解析 SSPanel 的 server 字段格式
- ✅ **一键脚本友好** - 无需额外配置面板类型

## 📋 支持的节点类型

| 节点类型 | Sort值 | 内核支持 | 状态 |
|---------|--------|----------|------|
| VLESS | 15 | Xray, Sing | ✅ |
| VLESS Reality | 16 | Xray, Sing | ✅ |
| Trojan | 14 | Xray, Sing | ✅ |
| VMess | 11,12 | Xray, Sing | ✅ |
| Shadowsocks | 0,10 | Xray, Sing | ✅ |

## 🔧 配置说明

### 基础配置 (单节点)

```json
{
  "Log": {
    "Level": "info",
    "Output": ""
  },
  "Cores": [
    {
      "Type": "xray",
      "Log": {
        "Level": "info",
        "Timestamp": true
      }
    }
  ],
  "Nodes": [
    {
      "Core": "xray",
      "ApiConfig": {
        "ApiHost": "https://your-panel.com",
        "ApiKey": "your-mukey-here",
        "NodeID": 1,
        "NodeType": "vless",
        "Timeout": 30
      },
      "Options": {
        "ListenIP": "0.0.0.0",
        "SendIP": "0.0.0.0",
        "EnableProxyProtocol": false,
        "EnableTFO": true,
        "DNSType": "ipv4_only",
        "LimitConfig": {
          "EnableRealtime": true,
          "SpeedLimit": 0,
          "IPLimit": 0,
          "ConnLimit": 0
        },
        "CertConfig": {
          "CertMode": "none"
        }
      }
    }
  ]
}
```

### 多内核配置

参考 `config_sspanel_multicore.json` 文件，支持同时运行多个内核和多个节点。

## 🛠️ 安装使用

### 1. 编译

```bash
cd V2bX
go build -o V2bX main.go
```

### 2. 配置

修改配置文件中的以下参数：
- `ApiHost`: 你的面板地址
- `ApiKey`: 面板的 muKey (在 .env 文件中)
- `NodeID`: 节点ID
- `NodeType`: 节点类型 (vless/trojan/vmess/shadowsocks)

### 3. 运行

```bash
./V2bX -config config_sspanel.json
```

## 📡 API 对接

V2bX 会自动调用以下 SSPanel API：

- `GET /mod_mu/nodes/{id}/info?key={mukey}` - 获取节点配置
- `GET /mod_mu/users?key={mukey}&node_id={id}` - 获取用户列表
- `POST /mod_mu/users/traffic?key={mukey}&node_id={id}` - 上报流量数据
- `POST /mod_mu/users/aliveip?key={mukey}&node_id={id}` - 上报在线用户

## 🔐 VLESS Reality 配置

在面板中创建 VLESS Reality 节点时，server 字段格式：

```
example.com;port=443&flow=xtls-rprx-vision&security=reality&dest=www.microsoft.com:443&serverName=www.microsoft.com&privateKey=xxx&shortId=xxx
```

V2bX 会自动解析这些参数并生成正确的配置。

## 🐛 故障排除

### 1. 连接失败
- 检查 ApiHost 和 ApiKey 是否正确
- 确认面板的 muKey 设置正确
- 检查防火墙设置

### 2. 节点配置错误
- 确认节点的 sort 值正确
- 检查 server 字段格式是否符合要求
- 查看 V2bX 日志获取详细错误信息

### 3. 用户无法连接
- 检查节点状态是否正常
- 确认用户有权限使用该节点
- 检查证书配置是否正确

## 📝 日志

V2bX 会输出详细的日志信息，包括：
- 节点配置获取状态
- 用户列表同步状态
- 流量上报状态
- 错误信息和调试信息

建议在测试时将日志级别设置为 `debug` 以获取更多信息。

## 🤝 支持

如果遇到问题，请检查：
1. V2bX 日志输出
2. 面板后台日志
3. 网络连接状态
4. 配置文件格式

---

**注意**: 这个版本专门为 SSPanel-UIM 优化，不再支持 V2Board 面板。如需 V2Board 支持，请使用原版 V2bX。

### 专用 Hysteria2 节点的接收缓冲区（可选）

适用于 Linux、systemd 和 Python 3。用 root 执行 `python3 scripts/hy2_rmem.py install`。
脚本随 V2bX 服务启动，在读取 /etc/V2bX/config.json 并确认所有节点均为 hysteria2 后，
将主机级 net.core.rmem_default 和 net.core.rmem_max 的下限设为 2 MiB，保留更高的值。
安装操作不会重启 V2bX。已有主机可用 `systemctl start v2bx-hy2-rmem.service` 立即应用，
已有套接字保持原值。新建套接字会受系统默认值影响，包括同机其他应用。

可用内存低于 512 MiB 时跳过。应用后每分钟检查一次，连续三次低于 512 MiB、
单次低于 256 MiB 或 Swap 用量增加超过 128 MiB 时恢复原值，并在
`/var/lib/v2bx-hy2-rmem/rollback` 留下暂停标记。排查后才可手动移除此标记并重新启动优化服务。
如需停用，先执行 `systemctl disable --now v2bx-hy2-rmem.service`，
再执行 `python3 /usr/local/libexec/v2bx-hy2-rmem.py restore`。
