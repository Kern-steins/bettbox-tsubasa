// Bettbox Tsubasa 312.25 · 请在本地副本填写，切勿公开包含密码的脚本。
// 方法一：把完整的 tsubasa:// 链接填入 link，server、port、password 将被忽略。
// 方法二：link 留空，填写 server、port、password 和 tun-addr。
// 多个节点请复制下方整段 { ... }，每个节点使用不同名称。
const TSUBASA_NODES = [
  {
    name: "Tsubasa-01",
    link: "",
    server: "",
    port: 15300,
    password: "",
    "tun-addr": "", // 手机的隧道地址，如 10.9.0.2/24。留空优先用链接中的 ip。
    streams: true,  // 服务端没有开启 -streams 时会自动使用隧道内 TCP。
    preconnect: false, // Android 可设为 true，在 VPN 就绪后预连接当前选择的节点。
    fec: true,      // 按服务端的 -fec 设置修改。
    udp: true,
    paths: 1,
  },
];

// 留空时追加到可见的手选组。也可指定准确的组名，如 ["🚀 节点选择", "Proxy"]。
const TSUBASA_GROUPS = [];

// 以下无需修改。Bettbox 的脚本引擎没有浏览器的 URL 对象。
function parseTsubasaLink(link) {
  const match = /^tsubasa:\/\/([^/?#]+)@(\[[^\]]+\]|[^:/?#@\s]+):(\d+)\/?(?:\?([^#]*))?(?:#.*)?$/i.exec(link);
  if (!match) throw new Error("Tsubasa 链接格式错误，请检查地址和端口");
  const params = Object.create(null);
  let password;
  try {
    password = decodeURIComponent(match[1]);
    for (const item of (match[4] || "").split("&")) {
      const split = item.indexOf("=");
      if (split < 0) continue;
      const key = decodeURIComponent(item.slice(0, split));
      params[key] = decodeURIComponent(item.slice(split + 1).replace(/\+/g, " "));
    }
  } catch (_) {
    throw new Error("Tsubasa 链接编码无效，请重新复制完整链接");
  }
  if ((params.transport && params.transport !== "udp") || params.via || params.also) {
    throw new Error("当前内核仅支持 Tsubasa 直连 UDP 链接");
  }
  const node = {
    server: match[2].replace(/^\[|\]$/g, ""),
    port: Number(match[3]),
    password,
    "tun-addr": params.ip,
  };
  if (params.obfs) node.obfs = params.obfs;
  if (params.look) {
    node.look = params.look;
    node.sni = params.sni;
  }
  return node;
}

function checkTsubasaAddress(value) {
  const [ip, prefix] = String(value).split(",")[0].trim().split("/");
  const bytes = ip.split(".");
  if (bytes.length !== 4 || bytes.some(s => !/^\d{1,3}$/.test(s) || Number(s) > 255) ||
      !/^\d{1,2}$/.test(prefix) || Number(prefix) > 32) {
    throw new Error("tun-addr 请填写手机的 IPv4 地址和前缀长度，如 10.9.0.2/24");
  }
  const size = 2 ** (32 - Number(prefix));
  const host = bytes.reduce((n, b) => n * 256 + Number(b), 0) % size;
  if (size > 2 && (host === 0 || host === size - 1)) {
    throw new Error("请在 tun-addr 填写手机独用的地址，如 10.9.0.2/24，不能使用网段或广播地址");
  }
}

function addTsubasa(config) {
  const proxies = config.proxies || [];
  const groups = config["proxy-groups"] || [];
  const names = [];
  for (const entry of TSUBASA_NODES) {
    const { link = "", ...fields } = entry;
    if (!link.trim() && !fields.server && !fields.password) continue;
    const node = { ...fields, ...(link.trim() ? parseTsubasaLink(link.trim()) : {}), type: "tsubasa" };
    node["tun-addr"] = fields["tun-addr"] || node["tun-addr"] || "10.9.0.2/24";
    if (!node.name || !node.server || !node.password || !Number.isInteger(node.port) ||
        node.port < 1 || node.port > 65535) {
      throw new Error("请检查 Tsubasa 节点名称、服务器、端口和密码");
    }
    checkTsubasaAddress(node["tun-addr"]);
    const existing = proxies.find(p => p.name === node.name);
    if (names.includes(node.name) || groups.some(g => g.name === node.name) ||
        (existing && Object.keys(node).some(k => node[k] !== existing[k]))) {
      throw new Error("Tsubasa 节点重名，请修改 name");
    }
    if (!existing) proxies.push(node);
    names.push(node.name);
  }
  if (!names.length) return config;
  config.proxies = proxies;

  const targets = groups.filter(g => g.type === "select" && g.name !== "GLOBAL" &&
    (TSUBASA_GROUPS.length ? TSUBASA_GROUPS.includes(g.name) : !g.hidden));
  if (TSUBASA_GROUPS.some(name => !targets.some(g => g.name === name))) {
    throw new Error("TSUBASA_GROUPS 中指定的手选组不存在，请核对名称和表情符号");
  }
  for (const group of targets) {
    // 自动收录所有节点的组交给 Mihomo 处理，保留原有的过滤条件。
    if (!TSUBASA_GROUPS.length && (group["include-all"] || group["include-all-proxies"])) continue;
    const members = group.proxies || [];
    for (const name of names) if (!members.includes(name)) members.push(name);
    group.proxies = members;
  }
  if (!targets.length) {
    let name = "Tsubasa 手选";
    while (proxies.some(p => p.name === name) || groups.some(g => g.name === name) ||
           (config["proxy-providers"] || {})[name]) name += "+";
    groups.push({ name, type: "select", proxies: names });
    config["proxy-groups"] = groups;
  }
  return config;
}

// 如已有覆写脚本，保留原来的 main，把它最后的 return config 改成 return addTsubasa(config)。
function main(config) {
  return addTsubasa(config);
}
