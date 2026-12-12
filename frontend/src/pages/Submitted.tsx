import './Submitted.css'

interface Props {
  path?: string
  moderationEnabled?: boolean
}

export function Submitted({ moderationEnabled = true }: Props) {
  return (
    <div class="submitted-page">
      <div class="submitted-card">
        <div class="submitted-icon">✓</div>
        <h1>Event Submitted!</h1>
        <p>
          {moderationEnabled
            ? "Your event has been submitted for review. We'll email you when it's approved."
            : 'Your event has been published.'}
        </p>
        <a href="/" class="btn btn-primary">Back to Calendar</a>
      </div>
    </div>
  )
}
