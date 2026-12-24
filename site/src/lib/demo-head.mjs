// The dashboard's index.html names nothing but "Trail", which is all a chat or a feed shows for a shared demo
// link. The public demo gets a title, a description and a preview card; a self-hosted dashboard does not.
const TITLE = 'Trail demo: a dashboard with sample data'
const DESCRIPTION = 'Click around the Trail dashboard with made-up sites and sample data. Read-only, no sign-up.'

export function withPreviewTags(html, siteUrl) {
  const url = siteUrl.replace(/\/+$/, '')
  const tags = [
    `<title>${TITLE}</title>`,
    `<meta name="description" content="${DESCRIPTION}" />`,
    `<link rel="canonical" href="${url}/demo" />`,
    `<meta property="og:type" content="website" />`,
    `<meta property="og:title" content="${TITLE}" />`,
    `<meta property="og:description" content="${DESCRIPTION}" />`,
    `<meta property="og:url" content="${url}/demo" />`,
    `<meta property="og:image" content="${url}/og.png" />`,
    `<meta name="twitter:card" content="summary_large_image" />`,
  ].join('\n    ')
  const out = html.replace(/<title>[^<]*<\/title>/, () => tags)
  if (out === html) throw new Error('demo: index.html has no <title> to replace')
  return out
}
