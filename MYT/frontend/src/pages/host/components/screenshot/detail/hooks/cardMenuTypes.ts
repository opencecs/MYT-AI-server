
// cardMenuTypes（hooks）：模块文件。
import type { MenuItemConfig } from '../../../../../../components/device/AndroidContextMenu'

/**
 * 带 v4Hide 扩展的菜单项/组类型（V4 无对应 SDK 端点的项在 V4 下隐藏）。
 * ScreenshotCard（卡片右键）与 SlotContextMenu（坑位表）共用——两处的菜单
 * 结构同源，v4Hide 过滤约定一致（见各自渲染处的 filter）。
 */
export type CardMenuItem = MenuItemConfig & {
	v4Hide?: boolean // V4 无对应 SDK 端点 → V4 下隐藏
	v2Hide?: boolean // V2 Web 无对应接口 → V2 下隐藏（G1 审计：标签）
}
export type CardMenuGroup = { items: CardMenuItem[]; danger?: boolean; title?: string }

/**
 * 按部署模式裁剪菜单树（ScreenshotCard 与 SlotContextMenu 共用，替代各自渲染处的 filter）：
 * v4Hide/v2Hide 递归过滤（含二级子菜单项），空子菜单组剔除、子菜单全空的父项剔除。
 * 其余模式（local/public）原样全量返回。
 */
export function filterCardMenuGroups(groups: CardMenuGroup[], isV4: boolean, isV2: boolean): CardMenuGroup[] {
	if (!isV4 && !isV2) return groups
	const cutItems = (items: CardMenuItem[]): CardMenuItem[] =>
		items
			.filter(it => !(isV4 && it.v4Hide) && !(isV2 && it.v2Hide))
			.map(it => (it.children
				? { ...it, children: filterCardMenuGroups(it.children as CardMenuGroup[], isV4, isV2).filter(g => g.items.length > 0) }
				: it))
			.filter(it => !it.children || it.children.length > 0)
	return groups
		.map(g => ({ ...g, items: cutItems(g.items) }))
		.filter(g => g.items.length > 0)
}
