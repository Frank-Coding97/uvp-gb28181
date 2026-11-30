/**
 * https://cn.vitejs.dev/config/dep-optimization-options#optimizedeps-exclude
 * 在 Vite 的配置文件 vite.config.ts 中，optimizeDeps 选项用于配置依赖优化，特别是预构建步骤，以提高开发和构建性能。
 * 这种情况尤其需要注意，当你禁止浏览器缓存时就必须将对应模块加载到依赖预构建，否则跳转时会频繁出现页面刷新的问题，因为它无法在浏览器缓存也没有在本地node_modules/.vite内缓存。
 * 如果使用的第三方库是全局引入，也就是src/main.ts文件里，那么它就会自动被vite缓存到node_modules/.vite，此时就不用将该第三方库做依赖预构建(添加到include内)。
 */
const include = [
  // 绝对核心依赖（应用启动必需）
  "vue",
  "vue-router",
  "pinia",
  "axios",
  // Arco Design 核心
  "@arco-design/web-vue",
  // 只在懒加载页面里用到（s-qrcode-draw / share 页），启动扫描漏掉就会在
  // 首次打开“SIP 接入信息”时被当场发现 ⇒ Vite 临时重跑预构建 ⇒ 旧 hash 的
  // deps 请求 504（Outdated Optimize Dep）⇒ 之后所有动态 import 全都失败。
  "qrcode",
  // 设备列表进入时就会加载地图依赖，启动时一并预构建。
  "maplibre-gl"
];

/**
 * 在预构建中强制排除的依赖项
 * 如果你有某些依赖包不希望被预构建，可以使用 exclude 属性来排除它们。
 */
const exclude = [];

export { include, exclude };
