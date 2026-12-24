import type { UserRole } from "@buzz/auth/roles";

import { roleLabel } from "~/app/portal/_lib/roles";
import { Badge } from "~/components/ui/badge";
import { cn } from "~/lib/utils";

const roleClass = {
  SUPER_ADMIN: "bg-navy-deep text-gold-bright border-transparent",
  ADMIN: "bg-gold-bright text-navy-deep border-transparent",
  MEMBER: "border-navy-deep text-navy-deep",
} satisfies Record<UserRole, string>;

/** One pill for the roster, the member card, and the CSV's sibling on screen. */
export function RoleBadge({
  role,
  className,
}: {
  role: UserRole;
  className?: string;
}) {
  return (
    <Badge
      variant={role === "MEMBER" ? "outline" : undefined}
      className={cn(roleClass[role], className)}
    >
      {roleLabel(role)}
    </Badge>
  );
}
