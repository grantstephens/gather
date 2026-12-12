export type ImageDisplay = '' | 'cropped' | 'full'

/** Whether an event's image is shown full height: the event's own choice, else the site default. */
export function isFullHeight(choice: string | undefined, siteDefault: boolean): boolean {
  return choice ? choice === 'full' : siteDefault
}
