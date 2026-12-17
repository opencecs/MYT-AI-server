import { useCallback, useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import * as V4Service from '../../../../../bindings/github.com/moyunteng/myt/services/v4hostsvc/v4servicewrapper'
import type { V4ImageOption, V4KernelOption } from '../../../../../bindings/github.com/moyunteng/myt/services/v4hostsvc/models'

/**
 * V4 创建弹窗的选项数据 hook（从 CreateInstanceV4Dialog.tsx 拆出）：
 * 镜像 + 内核：打开即并行拉（镜像目录由 SDK 统一管理；内核是宿主机资源），并派生
 * 两个下拉的 options。
 *
 * backend 说明：上游 v0.9.0 起单套 tebox 栈、/backend/list 已删除（ListBackends 接口
 * 同步移除），backend 恒传空 = 服务端默认后端，弹窗不再展示后端下拉。
 */
// /android/kernels 在 SDK 侧 tebox-minimal 容器缺失时恒 503（对接指南：修复前不要
// 调用）。失败一次后按主机记忆（进程内会话级），本会话后续打开弹窗不再调用——
// 否则每次打开都重放注定失败的请求，主程序日志刷 ERR。SDK 修复后重启客户端恢复；
// 失败期间内核下拉退化为「服务端默认内核」（kernel 参数不传，走服务端内置内核）。
const kernelsFailedHosts = new Set<string>()

export function useV4CreateOptions(host: string) {
  const { t } = useTranslation()
  const [images, setImages] = useState<V4ImageOption[]>([])
  const [kernels, setKernels] = useState<V4KernelOption[]>([])
  const [variant, setVariant] = useState('')
  const [kernel, setKernel] = useState('')
  const [loadingOptions, setLoadingOptions] = useState(true)
  const [optionsError, setOptionsError] = useState('')

  useEffect(() => {
    let cancelled = false
    setLoadingOptions(true)
    Promise.all([
      V4Service.ListImages(host).catch(() => null as V4ImageOption[] | null),
      kernelsFailedHosts.has(host)
        ? Promise.resolve(null as V4KernelOption[] | null)
        : V4Service.ListKernels(host).catch(() => null as V4KernelOption[] | null),
    ]).then(([imgList, kerList]) => {
      if (cancelled) return
      if (imgList === null) {
        setOptionsError(t('instances.create.imagesLoadFailed'))
      } else {
        const imgs = (imgList ?? []) as V4ImageOption[]
        setImages(imgs)
        // 默认选第一个可用变体；没有可用变体则留空（= 用服务端默认系统镜像）
        const ready = imgs.find(i => i.ready)
        setVariant(ready?.variant ?? '')
      }
      // 内核：拉取失败与列表为空都不报错，下拉显示「服务端默认」、不传 kernel 参数；
      // 拉到列表则默认选第一项（需求：默认使用第一个内核）。
      // 失败（503/容器缺失等）按主机记忆，后续打开弹窗直接跳过调用。
      if (kerList === null) {
        kernelsFailedHosts.add(host)
      } else {
        const ks = (kerList ?? []) as V4KernelOption[]
        setKernels(ks)
        setKernel(ks[0]?.path ?? '')
      }
      setLoadingOptions(false)
    })
    return () => { cancelled = true }
  }, [host, t])

  const imageOptions = useMemo(
    () => [
      { value: '', label: t('instances.create.imageServerDefault') },
      ...images.map(i => ({
        value: i.variant,
        label: i.ready ? i.variant : `${i.variant} ${t('instances.create.imageNotReady')}`,
        disabled: !i.ready,
      })),
    ],
    [images, t],
  )

  // 内核下拉：'' = 服务端默认（不传 kernel，走服务端内置内核）；拉取失败/列表为空时
  // 只剩这一项，下拉自然退化为「服务端默认」
  const kernelOptions = useMemo(
    () => [
      { value: '', label: t('instances.create.kernelServerDefault') },
      ...kernels.map(k => ({ value: k.path, label: k.name })),
    ],
    [kernels, t],
  )

  // 数字校验：留空走服务端默认（传 0 = omitempty 不传），填了必须是正整数
  const numOrZero = useCallback((raw: string): number => {
    const v = Number(raw.trim())
    return Number.isFinite(v) && v > 0 ? Math.floor(v) : 0
  }, [])

  return {
    images, kernels,
    variant, setVariant, kernel, setKernel,
    loadingOptions, optionsError,
    imageOptions, kernelOptions, numOrZero,
  }
}
