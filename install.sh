#!/bin/bash

red='\033[0;31m'
green='\033[0;32m'
yellow='\033[0;33m'
plain='\033[0m'

cur_dir=$(pwd)

# Keep first install and "v2bx generate" on the same audited HY2 template.
fetch_helpers() (
    cd "$1" || exit 1
    local base="https://raw.githubusercontent.com/williamszey/V2bX-script/cc843cf973d2d2e03b505db8d4712d49bd6397c4"
    local name
    for name in initconfig.sh V2bX.sh V2bX.service; do
        curl -fsSL --retry 2 --max-time 45 "$base/$name" -o "$name" || exit 1
    done
    sha256sum -c - <<'CHECKSUMS'
94a9f5e34bef7dfe85093405cdba6a56bfd3d2f00fd8da23479452cc8a9daa70  initconfig.sh
03e25623d29ecf5ec562b4edf40b313f15004bb5396b24bd4a890ac71f0cd589  V2bX.sh
e86cf792309dc6132ab13da4256ce60d60ab810d372062164bce337604a254ac  V2bX.service
CHECKSUMS
)

# An upgrade preserves config.json. Migrate only the exact legacy wizard output.
upgrade_stock_hy2() (
    local file=$1 tmp backup
    local old=3c387fbe6719bf4cb3b4a8e227ec2dedb20c42324eb5112b53a93328b34d5106
    local new=058e39574c61b8d3a8ab23812c616cca16f5fb06298865deb2894ee5f8954e40
    [[ -f "$file" && ! -L "$file" ]] || exit 0
    printf '%s  %s\n' "$old" "$file" | sha256sum -c - >/dev/null 2>&1 || exit 0
    tmp=$(mktemp "$file.new.XXXXXX") || exit 1
    trap 'rm -f -- "$tmp"' EXIT
    cp -p "$file" "$tmp" || exit 1
    sed -e '/^    - reject(geosite:cn)$/d' -e '/^    - reject(geoip:cn)$/d' "$file" > "$tmp" || exit 1
    printf '%s  %s\n' "$new" "$tmp" | sha256sum -c - >/dev/null || exit 1
    backup=$(mktemp "$file.bak.XXXXXX") || exit 1
    cp -p "$file" "$backup" || exit 1
    printf '%s  %s\n' "$old" "$backup" "$old" "$file" | sha256sum -c - >/dev/null || exit 1
    mv -f "$tmp" "$file" || exit 1
    echo "已移除旧版 HY2 模板的两条 CN 拒绝规则，原配置已备份到 $backup"
)

unpack_v2bx_bundle() {
    local archive=$1 destination=$2
    unzip -q "$archive" -d "$destination" || return 1
    [[ -f "$destination/V2bX" && -s "$destination/V2bX" ]] || return 1
    chmod +x "$destination/V2bX"
}

# Exercise the release layout locally without installing packages, changing services or touching /etc.
if [[ ${1:-} == --verify-bundle ]]; then
    if [[ $# != 3 || ! -f "$2" || ! -d "$3" || -n $(ls -A "$3") ]]; then
        echo '用法: bash install.sh --verify-bundle <发布 ZIP> <空的测试目录>' >&2
        exit 2
    fi
    unpack_v2bx_bundle "$2" "$3"
    exit $?
fi

# check root
[[ $EUID -ne 0 ]] && echo -e "${red}错误：${plain} 必须使用root用户运行此脚本！\n" && exit 1

# check os
if [[ -f /etc/redhat-release ]]; then
    release="centos"
elif cat /etc/issue | grep -Eqi "alpine"; then
    release="alpine"
elif cat /etc/issue | grep -Eqi "debian"; then
    release="debian"
elif cat /etc/issue | grep -Eqi "ubuntu"; then
    release="ubuntu"
elif cat /etc/issue | grep -Eqi "centos|red hat|redhat|rocky|alma|oracle linux"; then
    release="centos"
elif cat /proc/version | grep -Eqi "debian"; then
    release="debian"
elif cat /proc/version | grep -Eqi "ubuntu"; then
    release="ubuntu"
elif cat /proc/version | grep -Eqi "centos|red hat|redhat|rocky|alma|oracle linux"; then
    release="centos"
elif cat /proc/version | grep -Eqi "arch"; then
    release="arch"
else
    echo -e "${red}未检测到系统版本，请联系脚本作者！${plain}\n" && exit 1
fi

arch=$(uname -m)

if [[ $arch == "x86_64" || $arch == "x64" || $arch == "amd64" ]]; then
    arch="64"
elif [[ $arch == "aarch64" || $arch == "arm64" ]]; then
    arch="arm64-v8a"
elif [[ $arch == "s390x" ]]; then
    arch="s390x"
else
    arch="64"
    echo -e "${red}检测架构失败，使用默认架构: ${arch}${plain}"
fi

echo "架构: ${arch}"

if [ "$(getconf WORD_BIT)" != '32' ] && [ "$(getconf LONG_BIT)" != '64' ] ; then
    echo "本软件不支持 32 位系统(x86)，请使用 64 位系统(x86_64)，如果检测有误，请联系作者"
    exit 2
fi

# os version
if [[ -f /etc/os-release ]]; then
    os_version=$(awk -F'[= ."]' '/VERSION_ID/{print $3}' /etc/os-release)
fi
if [[ -z "$os_version" && -f /etc/lsb-release ]]; then
    os_version=$(awk -F'[= ."]+' '/DISTRIB_RELEASE/{print $2}' /etc/lsb-release)
fi

if [[ x"${release}" == x"centos" ]]; then
    if [[ ${os_version} -le 6 ]]; then
        echo -e "${red}请使用 CentOS 7 或更高版本的系统！${plain}\n" && exit 1
    fi
    if [[ ${os_version} -eq 7 ]]; then
        echo -e "${red}注意： CentOS 7 无法使用hysteria1/2协议！${plain}\n"
    fi
elif [[ x"${release}" == x"ubuntu" ]]; then
    if [[ ${os_version} -lt 16 ]]; then
        echo -e "${red}请使用 Ubuntu 16 或更高版本的系统！${plain}\n" && exit 1
    fi
elif [[ x"${release}" == x"debian" ]]; then
    if [[ ${os_version} -lt 8 ]]; then
        echo -e "${red}请使用 Debian 8 或更高版本的系统！${plain}\n" && exit 1
    fi
fi

install_base() {
    if [[ x"${release}" == x"centos" ]]; then
        yum install epel-release wget curl unzip tar crontabs socat ca-certificates -y
        update-ca-trust force-enable
    elif [[ x"${release}" == x"alpine" ]]; then
        apk add wget curl unzip tar socat ca-certificates
        update-ca-certificates
    elif [[ x"${release}" == x"debian" ]]; then
        apt-get update -y
        apt install wget curl unzip tar cron socat ca-certificates -y
        update-ca-certificates
    elif [[ x"${release}" == x"ubuntu" ]]; then
        apt-get update -y
        apt install wget curl unzip tar cron socat -y
        apt-get install ca-certificates wget -y
        update-ca-certificates
    elif [[ x"${release}" == x"arch" ]]; then
        pacman -Sy
        pacman -S --noconfirm --needed wget curl unzip tar cron socat
        pacman -S --noconfirm --needed ca-certificates wget
    fi
}

# 0: running, 1: not running, 2: not installed
check_status() {
    if [[ ! -f /usr/local/V2bX/V2bX ]]; then
        return 2
    fi
    if [[ x"${release}" == x"alpine" ]]; then
        temp=$(service V2bX status | awk '{print $3}')
        if [[ x"${temp}" == x"started" ]]; then
            return 0
        else
            return 1
        fi
    else
        temp=$(systemctl status V2bX | grep Active | awk '{print $3}' | cut -d "(" -f2 | cut -d ")" -f1)
        if [[ x"${temp}" == x"running" ]]; then
            return 0
        else
            return 1
        fi
    fi
}

install_V2bX() {
    local release_dir last_version url
    release_dir=$(mktemp -d) || return 1
    if [[ $# == 0 ]]; then
        last_version=$(curl -fsSL "https://api.github.com/repos/williamszey/V2BX-malio/releases/latest" | grep '"tag_name":' | sed -E 's/.*"([^"]+)".*/\1/')
        if [[ -z "$last_version" ]]; then
            echo -e "${red}无法读取 V2bX-malio 发布版本，请稍后重试或指定版本。${plain}"
            rm -rf -- "$release_dir"
            return 1
        fi
    else
        last_version=$1
    fi
    url="https://github.com/williamszey/V2BX-malio/releases/download/${last_version}/V2bX-linux-${arch}.zip"
    echo -e "${green}准备安装 V2bX-malio ${last_version}${plain}"
    if ! curl -fsSL --retry 2 "$url" -o "$release_dir/bundle.zip" ||
       ! unpack_v2bx_bundle "$release_dir/bundle.zip" "$release_dir/release"; then
        echo -e "${red}未能下载或解包 V2bX-malio ${last_version}。${plain}"
        rm -rf -- "$release_dir"
        return 1
    fi
    if ! fetch_helpers "$release_dir" || ! upgrade_stock_hy2 /etc/V2bX/hy2config.yaml; then
        echo "配置脚本校验或 HY2 默认配置迁移失败，已停止安装。" >&2
        rm -rf -- "$release_dir"
        return 1
    fi
    local staged_binary
    if ! mkdir -p /usr/local/V2bX ||
       ! staged_binary=$(mktemp /usr/local/V2bX/.V2bX.XXXXXX); then
        rm -rf -- "$release_dir"
        return 1
    fi
    if ! install -m 755 "$release_dir/release/V2bX" "$staged_binary" ||
       ! rm -- "$release_dir/release/V2bX" ||
       ! cp -R "$release_dir/release/." /usr/local/V2bX/ ||
       ! mv -f -- "$staged_binary" /usr/local/V2bX/V2bX; then
        rm -f -- "$staged_binary"
        rm -rf -- "$release_dir"
        return 1
    fi
    cd "$release_dir/release" || return 1

    mkdir /etc/V2bX/ -p
    cp geoip.dat /etc/V2bX/
    cp geosite.dat /etc/V2bX/
    if [[ x"${release}" == x"alpine" ]]; then
        rm /etc/init.d/V2bX -f
        cat <<EOF > /etc/init.d/V2bX
#!/sbin/openrc-run

name="V2bX"
description="V2bX"

command="/usr/local/V2bX/V2bX"
command_args="server"
command_user="root"

pidfile="/run/V2bX.pid"
command_background="yes"

depend() {
        need net
}
EOF
        chmod +x /etc/init.d/V2bX
        rc-update add V2bX default
        echo -e "${green}V2bX ${last_version}${plain} 安装完成，已设置开机自启"
    else
        install -m 644 "$release_dir/V2bX.service" /etc/systemd/system/V2bX.service || return 1
        systemctl daemon-reload
        systemctl stop V2bX
        systemctl enable V2bX
        echo -e "${green}V2bX ${last_version}${plain} 安装完成，已设置开机自启"
    fi

    if [[ ! -f /etc/V2bX/config.json ]]; then
        cp config.json /etc/V2bX/
        echo -e ""
        echo -e "全新安装，请先参看教程：https://v2bx.v-50.me/，配置必要的内容"
        first_install=true
    else
        if [[ x"${release}" == x"alpine" ]]; then
            service V2bX start
        else
            systemctl start V2bX
        fi
        sleep 2
        check_status
        echo -e ""
        if [[ $? == 0 ]]; then
            echo -e "${green}V2bX 重启成功${plain}"
        else
            echo -e "${red}V2bX 可能启动失败，请稍后使用 V2bX log 查看日志信息，若无法启动，则可能更改了配置格式，请前往 wiki 查看：https://github.com/williamszey/V2BX-malio${plain}"
        fi
        first_install=false
    fi

    if [[ ! -f /etc/V2bX/dns.json ]]; then
        cp dns.json /etc/V2bX/
    fi
    if [[ ! -f /etc/V2bX/route.json ]]; then
        cp route.json /etc/V2bX/
    fi
    if [[ ! -f /etc/V2bX/custom_outbound.json ]]; then
        cp custom_outbound.json /etc/V2bX/
    fi
    if [[ ! -f /etc/V2bX/custom_inbound.json ]]; then
        cp custom_inbound.json /etc/V2bX/
    fi
    install -m 755 "$release_dir/V2bX.sh" /usr/bin/V2bX || return 1
    if [ ! -L /usr/bin/v2bx ]; then
        ln -s /usr/bin/V2bX /usr/bin/v2bx
        chmod +x /usr/bin/v2bx
    fi
    if [[ $first_install == true ]]; then
        source "$release_dir/initconfig.sh" || return 1
    fi
    cd "$cur_dir" || return 1
    rm -rf -- "$release_dir"
    if [[ ${BASH_SOURCE[0]} == install.sh || ${BASH_SOURCE[0]} == ./install.sh ]]; then
        rm -f install.sh
    fi
    echo -e ""
    echo "V2bX 管理脚本使用方法 (兼容使用V2bX执行，大小写不敏感): "
    echo "------------------------------------------"
    echo "V2bX              - 显示管理菜单 (功能更多)"
    echo "V2bX start        - 启动 V2bX"
    echo "V2bX stop         - 停止 V2bX"
    echo "V2bX restart      - 重启 V2bX"
    echo "V2bX status       - 查看 V2bX 状态"
    echo "V2bX enable       - 设置 V2bX 开机自启"
    echo "V2bX disable      - 取消 V2bX 开机自启"
    echo "V2bX log          - 查看 V2bX 日志"
    echo "V2bX x25519       - 生成 x25519 密钥"
    echo "V2bX generate     - 生成 V2bX 配置文件"
    echo "V2bX update       - 更新 V2bX"
    echo "V2bX update x.x.x - 更新 V2bX 指定版本"
    echo "V2bX install      - 安装 V2bX"
    echo "V2bX uninstall    - 卸载 V2bX"
    echo "V2bX version      - 查看 V2bX 版本"
    echo "------------------------------------------"
    # 首次安装询问是否生成配置文件
    if [[ $first_install == true ]]; then
        read -rp "检测到你为第一次安装V2bX,是否自动直接生成配置文件？(y/n): " if_generate
        if [[ $if_generate == [Yy] ]]; then
            generate_config_file
        fi
    fi
}

echo -e "${green}开始安装${plain}"
install_base
if [[ $# -eq 0 ]]; then
    install_V2bX
else
    install_V2bX "$1"
fi
