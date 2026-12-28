import { useState, useEffect } from 'preact/hooks'
import { pb, Tag, saveErrorMessage } from '../lib/pocketbase'
import './TagPicker.css'

interface Props {
  value: Tag[]
  onChange: (tags: Tag[]) => void
}

export function TagPicker({ value, onChange }: Props) {
  const [allTags, setAllTags] = useState<Tag[]>([])
  const [newTagName, setNewTagName] = useState('')
  const [loading, setLoading] = useState(true)
  const [creating, setCreating] = useState(false)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    async function loadTags() {
      try {
        const tags = await pb.collection('tags').getFullList<Tag>({
          sort: 'name',
        })
        setAllTags(tags)
      } catch (err) {
        console.error('Failed to load tags:', err)
      } finally {
        setLoading(false)
      }
    }
    loadTags()
  }, [])

  const toggleTag = (tag: Tag) => {
    const isSelected = value.some((t) => t.id === tag.id)
    if (isSelected) {
      onChange(value.filter((t) => t.id !== tag.id))
    } else {
      onChange([...value, tag])
    }
  }

  // Not a <form>: the picker sits inside the event form, which a nested submit would send.
  const createTag = async () => {
    if (creating || !newTagName.trim()) return
    setError(null)

    // Check if tag already exists
    const existing = allTags.find(
      (t) => t.name.toLowerCase() === newTagName.trim().toLowerCase()
    )
    if (existing) {
      if (!value.some((t) => t.id === existing.id)) {
        onChange([...value, existing])
      }
      setNewTagName('')
      return
    }

    setCreating(true)
    try {
      const newTag = await pb.collection('tags').create<Tag>({
        name: newTagName.trim(),
      })
      // the server answers with the existing row when someone else's is pending
      setAllTags([...allTags, newTag])
      onChange([...value, newTag])
      setNewTagName('')
    } catch (err) {
      console.error('Failed to create tag:', err)
      setError(saveErrorMessage(err, 'Failed to create tag'))
    } finally {
      setCreating(false)
    }
  }

  if (loading) {
    return <div class="tag-picker-loading">Loading tags...</div>
  }

  return (
    <div class="tag-picker">
      <div class="tag-picker-tags">
        {allTags.map((tag) => {
          const isSelected = value.some((t) => t.id === tag.id)
          return (
            <button
              key={tag.id}
              type="button"
              class={`tag-pill ${isSelected ? 'selected' : ''}`}
              style={tag.color ? { '--tag-color': tag.color } as any : undefined}
              onClick={() => toggleTag(tag)}
            >
              {tag.name}
              {isSelected && <span class="tag-check">&#10003;</span>}
            </button>
          )
        })}
        {allTags.length === 0 && (
          <span class="tag-picker-empty">No tags yet. Create one below.</span>
        )}
      </div>
      <div class="tag-picker-new">
        <input
          type="text"
          placeholder="Add new tag..."
          value={newTagName}
          onInput={(e) => setNewTagName((e.target as HTMLInputElement).value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter') {
              e.preventDefault()
              createTag()
            }
          }}
          disabled={creating}
        />
        <button type="button" class="btn btn-small" onClick={createTag} disabled={creating || !newTagName.trim()}>
          {creating ? '...' : 'Add'}
        </button>
      </div>
      {error && <div class="submit-error" role="alert">{error}</div>}
    </div>
  )
}
