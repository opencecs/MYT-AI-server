// 吹一吹前端动作（卡片右键/坑位表右键共用）。

import * as ScreencastService from '../../../../../../bindings/github.com/moyunteng/myt/services/screencastsvc/screencastservicewrapper'
import { showToast } from '../../../../../components/ui/Toast'
import { getErrorMessage } from '../../../../../utils/ui/error'

type TranslateFn = (key: string, opts?: Record<string, unknown>) => string

/**
 * 自动吹一吹：向该云机的投屏播放器下发吹气指令（合成吹气 PCM 注入 fkcam 虚拟麦克风）。
 * 依赖投屏播放器进程在跑——未在投屏时提示「请先开启投屏」。
 */
export async function blowOnce(t: TranslateFn, deviceIP: string, indexNum: number): Promise<void> {
  try {
    await ScreencastService.BlowToPlayer(deviceIP, indexNum)
    showToast(t('host:screenshot.blow.sent'), 'success')
  } catch (err) {
    const msg = getErrorMessage(err)
    // 未在投屏（后端 projection not running）→ 引导先开投屏
    showToast(
      String(msg.includes('projection not running') ? t('host:screenshot.blow.needCast') : t('host:screenshot.blow.failed', { error: msg })),
      'error',
    )
  }
}
