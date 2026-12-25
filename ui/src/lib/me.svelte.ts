// Who is signed in, and what they may do. The backend decides; this only keeps out of sight what it would refuse.

import type { Person, Role } from './api'

const RANK: Record<Role, number> = { viewer: 1, operator: 2, admin: 3 }

class Me {
  user = $state<Person | null>(null)

  can(role: Role): boolean {
    return !!this.user && RANK[this.user.role] >= RANK[role]
  }

  // Only the devices of some sites: what concerns all of them is not for this user.
  get limited(): boolean {
    return !!this.user?.limited
  }
}

export const me = new Me()
