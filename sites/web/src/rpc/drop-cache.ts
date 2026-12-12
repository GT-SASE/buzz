import { toast } from "sonner";

/**
 * Run a cache-dropping server action (`revalidatePages`, `revalidateBoard`,
 * ...) after Go has already saved. The action is a server action, not a Connect
 * call, so a rejection is not Go refusing the save: it only means the public
 * site may show the old page for a while. Warn with `stale` and return, so the
 * caller still toasts success, refreshes its queries and navigates.
 */
export async function dropCache(
  action: () => Promise<unknown>,
  stale: string,
): Promise<void> {
  try {
    await action();
  } catch {
    toast.warning(stale);
  }
}
