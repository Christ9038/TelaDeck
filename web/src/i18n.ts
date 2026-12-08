// Both languages sit side by side, so a string cannot exist in only one.
export type Pair = [en: string, zh: string]
export type Lang = 'en' | 'zh'

export const dict = {
  generate: ['Generate', '生成'], inpaint: ['Inpaint', '局部重绘'], storyboard: ['Storyboard', '分镜'],
  batch: ['Batch', '批量'], refmod: ['RefMod', 'RefMod'], quantize: ['Quantize', '模型量化'],
  jobs: ['Jobs & gallery', '任务与作品'], models: ['Models', '模型'], system: ['System', '系统'],
  service: ['API service', 'API 服务'],
  token: ['Access token', '访问令牌'], signIn: ['Sign in', '登录'],
  tokenHint: ['Printed when TelaDeck starts; also stored in <data dir>/token.', 'TelaDeck 启动时会打印，也保存在 <数据目录>/token。'],
  submit: ['Add to queue', '加入队列'], reset: ['Reset form', '清空表单'],
  extra: ['Extra arguments (one --key=value per line)', '额外参数（每行一个 --key=value）'],
  command: ['Command preview', '命令预览'], default: ['default', '默认'], unset: ['(default)', '（默认）'],
  upload: ['Upload', '上传'], browse: ['Browse', '浏览'], add: ['Add', '添加'], remove: ['Remove', '删除'],
  close: ['Close', '关闭'], choose: ['Choose', '选择'], up: ['Up', '上一级'], empty: ['Nothing here yet', '暂无内容'],
  path: ['Path or name', '路径或名称'], size: ['Size', '尺寸'], windows: ['Windows', '分窗'], strength: ['Strength', '强度'],
  copies: ['Copies', '份数'], mode: ['Mode', '方式'], invert: ['Invert', '反相'], grow: ['Grow px', '扩张像素'],
  feather: ['Feather px', '羽化像素'], uploading: ['Uploading…', '上传中…'],
  recipes: ['Quick start', '快速配方'], t2v: ['Text → video', '文生视频'], t2i: ['Text → image', '文生图'],
  ref2va: ['Reference → video', '参考生视频'], fl2va: ['First/last frame → video', '首尾帧生视频'],
  remake: ['Character swap', '角色替换'], hiRes: ['16 MP still', '1600 万像素图'],
  recipeNote: ['Recipes fill in the official flags; add your own prompt and references.', '配方会填入官方参数，提示词和素材请自行添加。'],
  maskTitle: ['Draw a mask', '绘制遮罩'], brush: ['Brush', '画笔'], erase: ['Eraser', '橡皮'], clear: ['Clear', '清除'],
  useMask: ['Use this mask', '使用该遮罩'], maskHint: ['Pick a canvas below, then paint the area to regenerate. For video the first frame is shown and the mask applies to all frames.', '先在下方选择底图/底片，再涂抹需要重绘的区域。视频显示首帧，遮罩应用于全部帧。'],
  shot: ['Shot', '镜头'], addShot: ['Add shot', '添加镜头'], importJson: ['Import JSON', '导入 JSON'], exportJson: ['Export JSON', '导出 JSON'],
  seconds: ['Seconds', '秒数'], frames: ['Frames', '帧数'], seed: ['Seed', '种子'], cfg: ['CFG', 'CFG'],
  prompt: ['Prompt', '提示词'], negative: ['Negative prompt', '反向提示词'], chain: ['Continue previous shot', '承接上一镜头'],
  auto: ['Auto', '自动'], yes: ['Yes', '是'], no: ['No', '否'], refs: ['References', '参考素材'],
  refmods: ['RefMods', 'RefMod 模块'], firstFrame: ['First frame (path, prev or none)', '首帧（路径、prev 或 none）'],
  lastFrame: ['Last frame (path, prev or none)', '尾帧（路径、prev 或 none）'],
  guides: ['Guide videos (one output each)', '引导视频（每个生成一个结果）'],
  existing: ['Existing modules', '已有模块'],
  status: ['Status', '状态'], queued: ['Queued', '排队中'], running: ['Running', '运行中'], completed: ['Completed', '已完成'],
  failed: ['Failed', '失败'], canceled: ['Canceled', '已取消'], cancel: ['Cancel', '取消'], delete: ['Delete', '删除'],
  confirmDelete: ['Delete this permanently?', '确定永久删除？'], reuse: ['Reuse settings', '复用参数'],
  download: ['Download', '下载'], terminal: ['Live preview & log', '实时预览与日志'], outputs: ['Outputs', '输出'],
  residentNote: ['Ran on the resident server: no step preview or log.', '由常驻服务执行：无逐步预览和日志。'],
  installed: ['Installed', '已安装'], catalog: ['Official downloads', '官方模型下载'], partial: ['Partial', '部分下载'],
  missing: ['Not installed', '未安装'], downloading: ['Downloading', '下载中'], error: ['Error', '出错'],
  source: ['Download source', '下载渠道'], verifying: ['Verifying', '校验中'], thirdParty: ['third-party mirror', '第三方转存'],
  notOnMS: ['Not on ModelScope; use Hugging Face', 'ModelScope 无此文件，请用 Hugging Face'],
  msNote: ['Every download is checked against the Hugging Face SHA-256.', '所有下载都按 Hugging Face 的 SHA-256 校验。'],
  licenseNote: ['Model weights have their own licenses; check each repository.', '模型权重有各自的许可协议，请查看对应仓库。'],
  doctor: ['Health check (tela doctor)', '环境检查（tela doctor）'], rerun: ['Run again', '重新检查'],
  env: ['Environment variables for tela', 'tela 环境变量'], save: ['Save', '保存'], saved: ['Saved', '已保存'],
  about: ['About', '关于'], license: ['tela is licensed under BSL 1.1; commercial use may need a license from its authors.', 'tela 使用 BSL 1.1 许可，商业使用可能需要向其作者获取授权。'],
  resident: ['Resident mode (keep models loaded)', '常驻模式（模型保持加载）'],
  residentHelp: ['Runs a loopback-only tela serve. Plain renders use it; everything else frees its VRAM and uses the CLI. Renders on it take their defaults from the startup arguments below.', '启动一个仅监听本机的 tela serve。普通生成走它，其他任务会先释放其显存再用命令行执行。走常驻服务的任务以下方启动参数作为默认值。'],
  enabled: ['Enabled', '启用'], port: ['Local port', '本机端口'], startArgs: ['Startup arguments (one per line)', '启动参数（每行一个）'],
  restart: ['Restart', '重启'], freeVram: ['Free VRAM', '释放显存'], ready: ['Ready', '就绪'], starting: ['Starting', '启动中'], stopped: ['Stopped', '未运行'],
  apiTitle: ['HTTP API', 'HTTP 接口'], tryIt: ['Try it', '在线试用'], send: ['Send', '发送'],
  authHelp: ['Send "Authorization: Bearer <token>".', '请求需带 "Authorization: Bearer <令牌>"。'],
  telaMissing: ['tela was not found. Install it, or start TelaDeck with --tela <path>.', '未找到 tela。请安装，或用 --tela <路径> 启动 TelaDeck。'],
} satisfies Record<string, Pair>

export type Key = keyof typeof dict

export const initialLang = (): Lang => {
  const saved = localStorage.getItem('lang')
  return saved === 'en' || saved === 'zh' ? saved : navigator.language.startsWith('zh') ? 'zh' : 'en'
}
