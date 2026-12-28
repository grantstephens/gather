import DOMPurify from 'dompurify'
import { marked } from 'marked'

// Descriptions come from anyone, so nothing that can pose as part of the site:
// no forms or their controls, and no styling to lay them over the page.
const FORBID_TAGS = ['form', 'input', 'button', 'select', 'textarea', 'option', 'fieldset', 'label', 'dialog', 'style']
const FORBID_ATTR = ['style', 'action', 'formaction', 'form']

/** Markdown as HTML that is safe to put in the page. */
export function renderMarkdown(source: string): string {
  return DOMPurify.sanitize(marked.parse(source) as string, { FORBID_TAGS, FORBID_ATTR })
}
