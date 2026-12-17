import { useState } from 'react'

/** 行内编辑 hook：点击进入编辑态，Enter/失焦保存、Escape 取消；save 失败回退旧值。 */
export function useInlineEdit(onSave: (id: string, value: string) => Promise<void>) {
  const [editingId, setEditingId] = useState<string | null>(null)
  const [editValue, setEditValue] = useState('')

  const startEdit = (id: string, e: React.MouseEvent) => {
    e.stopPropagation()
    setEditingId(id)
    setEditValue('')
  }
  const cancelEdit = () => { setEditingId(null); setEditValue('') }
  const saveNote = async (customValue?: string) => {
    if (!editingId) return
    const t = (customValue ?? editValue).trim()
    await onSave(editingId, t)
    setEditingId(null); setEditValue('')
  }

  return { editingId, editValue, setEditValue, startEdit, cancelEdit, saveNote }
}
