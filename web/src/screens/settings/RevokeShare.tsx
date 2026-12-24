// Revoking a share link asks first, as revoking a token does: the link may already be with a client, and it cannot
// be brought back. Used by Settings → Sharing and by the Share dialog.
import { useRef, useState } from 'react'
import { api } from '../../api/client'
import type { Share } from '../../api/types'
import { invalidate } from '../../api/useQuery'
import { writeFailed } from '../../shell/writes'
import { Button } from '../../ui/button'
import { Dialog } from '../../ui/dialog'
import { toast } from '../../ui/toast'

/** The Revoke button beside the one of link `id`: the place for the focus once its row is gone. */
function neighbour(id: string): HTMLElement | null {
  const all = [...document.querySelectorAll<HTMLElement>('[data-revoke]')]
  const i = all.findIndex((el) => el.dataset.revoke === id)
  return all[i + 1] ?? all[i - 1] ?? null
}

export function RevokeShare({ share, onClose }: { share: Share | null; onClose: () => void }) {
  const [busy, setBusy] = useState(false)
  const done = useRef<string | null>(null)
  const revoke = async (id: string) => {
    setBusy(true)
    try {
      await api.deleteShare(id)
      done.current = id
      invalidate('shares')
      toast('Link revoked. It stops working now.', { tone: 'good' })
      onClose()
    } catch (e) {
      writeFailed(e)
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog open={!!share} onOpenChange={(o) => !o && onClose()} title={share ? `Revoke link …${share.id.slice(-6)}?` : 'Revoke link'} size="sm" returnTo={() => (done.current ? neighbour(done.current) : null)}>
      <p className="muted">Everybody who has this link loses access at once. This cannot be undone; a new link has another address.</p>
      <div className="set-acts end" style={{ marginTop: 16 }}>
        <Button variant="ghost" onClick={onClose}>
          Cancel
        </Button>
        <Button variant="danger" disabled={busy} onClick={() => share && void revoke(share.id)}>
          Revoke link
        </Button>
      </div>
    </Dialog>
  )
}
