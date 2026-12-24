package codescript

// toolsProxyJS is the tools object: exact names, unique case/punctuation
// matches, and namespace members such as tools.github.get_me.
func toolsProxyJS() string {
	return `const __comparable = (name) => String(name).toLowerCase().replace(/[^a-z0-9]/g, "");
const __toolKeys = Object.keys(__tools);
function __uniqueKey(key, names) {
  const wanted = __comparable(key);
  const hits = [];
  for (const name of names) {
    if (__comparable(name) === wanted) hits.push(name);
  }
  return hits.length === 1 ? hits[0] : "";
}
function __segments(name) {
  return String(name).split("__").map(__comparable).filter((part) => part !== "");
}
function __starts(segments, start) {
  if (!start.length || segments.length < start.length) return false;
  for (let i = 0; i < start.length; i++) if (segments[i] !== start[i]) return false;
  return true;
}
const __nsCache = {};
function __namespace(prefix) {
  if (Object.prototype.hasOwnProperty.call(__nsCache, prefix)) return __nsCache[prefix];
  const start = __segments(prefix);
  const withMcp = start[0] === "mcp" ? start : ["mcp"].concat(start);
  const members = () => __pigo("missing", {name: prefix, namespace: true});
  const keys = [];
  for (const name of __toolKeys) {
    const segs = __segments(name);
    let cut = 0;
    if (segs.length > start.length && __starts(segs, start)) cut = start.length;
    else if (segs.length > withMcp.length && __starts(segs, withMcp)) cut = withMcp.length;
    if (!cut) continue;
    const rest = name.split("__").slice(cut).join("__");
    if (!rest || keys.indexOf(rest) >= 0) continue;
    keys.push(rest);
    members[rest] = __tools[name];
  }
  if (!keys.length) {
    __nsCache[prefix] = undefined;
    return undefined;
  }
  const proxy = new Proxy(members, {
    get(target, prop) {
      if (typeof prop !== "string" && typeof prop !== "number") return target[prop];
      const key = String(prop);
      if (Object.prototype.hasOwnProperty.call(target, key)) return target[key];
      const unique = __uniqueKey(key, keys);
      if (unique) return target[unique];
      const nested = __namespace(prefix + "__" + key);
      if (nested) return nested;
      return () => __pigo("missing", {name: prefix + "__" + key});
    }
  });
  __nsCache[prefix] = proxy;
  return proxy;
}
const tools = new Proxy(__tools, {
  get(target, prop) {
    if (typeof prop !== "string" && typeof prop !== "number") return target[prop];
    const key = String(prop);
    if (Object.prototype.hasOwnProperty.call(target, key)) return target[key];
    const unique = __uniqueKey(key, __toolKeys);
    if (unique) return target[unique];
    const ns = __namespace(key);
    if (ns) return ns;
    return () => __pigo("missing", {name: key});
  }
});
`
}
