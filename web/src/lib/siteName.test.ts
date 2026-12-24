import { expect, it } from 'vitest'
import { siteName } from './siteName'

it('names a website by its domain, and by its id too when the domain does not tell it apart', () => {
  const sites = [{ id: 'shop-eu', domain: 'shop.com' }, { id: 'shop-us', domain: 'shop.com' }, { id: 'docs', domain: 'docs.com' }]
  expect(sites.map((s) => siteName(s.id, sites))).toEqual(['shop.com (shop-eu)', 'shop.com (shop-us)', 'docs.com'])
  expect(siteName('gone', sites)).toBe('gone')
})
