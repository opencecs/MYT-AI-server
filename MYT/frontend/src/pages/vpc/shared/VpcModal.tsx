// VPC 选择弹窗（shared 版）：components/ui/Modal 的 VPC 域薄封装（视觉规格即 Modal 默认值）。

import type { ReactNode } from 'react'
import Modal from '../../../components/ui/Modal'

interface VpcModalProps {
  title: string
  subtitle?: string
  onClose: () => void
  children: ReactNode
  footer?: ReactNode
  width?: string
}

/**
 * VPC 页共享弹窗：遮罩 + 标题栏 + 关闭按钮 + 可选 footer。
 * 统一入口动画（useModalEnter，Modal 内置）与视觉规格（rounded-2xl / 头部下边框 / 底部按钮区）。
 */
export default function VpcModal({ title, subtitle, onClose, children, footer, width = 'w-[440px]' }: VpcModalProps) {
  return (
    <Modal title={title} subtitle={subtitle} footer={footer} width={width} onClose={onClose}>
      {children}
    </Modal>
  )
}
