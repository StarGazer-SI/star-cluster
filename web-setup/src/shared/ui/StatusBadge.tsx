import { AlertTriangle, CheckCircle2, CircleDashed, Clock3 } from 'lucide-react'
import type { ProbeStatus } from '@/shared/types/ops'

interface StatusBadgeProps {
  status: ProbeStatus
  label: string
}

const STYLE_MAP: Record<ProbeStatus, { wrap: string; Icon: typeof CheckCircle2 }> = {
  ready: {
    wrap: 'bg-status-ready-soft text-status-ready border-status-ready/20',
    Icon: CheckCircle2,
  },
  pending: {
    wrap: 'bg-status-pending-soft text-status-pending border-status-pending/20',
    Icon: Clock3,
  },
  error: {
    wrap: 'bg-status-error-soft text-status-error border-status-error/20',
    Icon: AlertTriangle,
  },
  idle: {
    wrap: 'bg-status-idle-soft text-status-idle border-status-idle/20',
    Icon: CircleDashed,
  },
}

export function StatusBadge({ status, label }: StatusBadgeProps) {
  const { wrap, Icon } = STYLE_MAP[status]
  return (
    <span
      className={`inline-flex items-center gap-1.5 rounded-full border px-2.5 py-0.5 text-xs font-medium whitespace-nowrap ${wrap}`}
    >
      <Icon className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
      <span>{label}</span>
    </span>
  )
}
