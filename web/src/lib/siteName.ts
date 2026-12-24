import type { Site } from '../api/types'

/** How a website is called in a list or a choice: its domain, with the id behind it when another one has the same domain. */
export function siteName(id: string, sites: Pick<Site, 'id' | 'domain'>[]): string {
  const domain = sites.find((x) => x.id === id)?.domain
  if (!domain) return id
  return sites.some((x) => x.id !== id && x.domain === domain) ? `${domain} (${id})` : domain
}
