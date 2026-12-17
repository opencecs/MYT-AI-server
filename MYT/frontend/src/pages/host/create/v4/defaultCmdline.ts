
// defaultCmdline（v4）：模块文件。
/**
 * 创建云机（V4）默认注入的内核 cmdline 参数。
 *
 * 来源：SDK 侧（孙洪达 2026-XX）提供的 tebox 创建实例示范配置，作为客户端
 * 创建时的 append 追加默认值（不覆盖服务端/镜像变体的必需参数，只追加）。
 *
 * 注意：androidboot.selinux 此处保持示范原值 permissive；如需 enforcing
 * 可在弹窗里手动编辑。rdinit / module.sig_enforce 为调试友好项。
 */
export const DEFAULT_CMDLINE_TOKENS: readonly string[] = [
  'console=ttyAMA0,115200',
  'earlycon=pl011,0x9000000',
  'ignore_loglevel',
  'androidboot.console=ttyAMA0',
  'androidboot.hardware=ranchu',
  'androidboot.selinux=permissive',
  'androidboot.zygote=zygote64',
  'androidboot.init_fatal_reboot_target=',
  'rdinit=/init',
  'module.sig_enforce=0',
]

/** 默认参数回填编辑框文本（每行一个 token，便于逐行查看/编辑）。 */
export const DEFAULT_CMDLINE_TEXT = DEFAULT_CMDLINE_TOKENS.join('\n')
