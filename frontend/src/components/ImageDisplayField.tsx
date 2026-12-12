import type { ImageDisplay } from '../lib/imageDisplay'

interface Props {
  value: ImageDisplay
  onChange: (v: ImageDisplay) => void
  siteDefaultFull: boolean
}

/** Lets an event choose how its image is shown on the event page. */
export function ImageDisplayField({ value, onChange, siteDefaultFull }: Props) {
  return (
    <div class="form-group">
      <label for="image_display">Image on event page</label>
      <select
        id="image_display"
        value={value}
        onChange={(e) => onChange((e.target as HTMLSelectElement).value as ImageDisplay)}
      >
        <option value="">Site default ({siteDefaultFull ? 'full height' : 'cropped'})</option>
        <option value="cropped">Cropped to a wide strip</option>
        <option value="full">Full height</option>
      </select>
    </div>
  )
}
