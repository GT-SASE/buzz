import { Code } from "@connectrpc/connect";
import { notFound } from "next/navigation";

/**
 * A missing event or member should be the portal 404, not a thrown RSC error
 * that Next renders as the marketing error page.
 *
 * Duck-typed on `code` rather than `instanceof`: the caller and the router may
 * each resolve `@trpc/server` (or `@connectrpc/connect`) from a different
 * package copy under the isolated install, and then `instanceof` lies. A tRPC
 * error's code is "NOT_FOUND"; a Connect error's is `Code.NotFound`.
 */
export async function orNotFound<T>(promise: Promise<T>): Promise<T> {
  try {
    return await promise;
  } catch (error) {
    if (
      typeof error === "object" &&
      error !== null &&
      "code" in error &&
      (error.code === "NOT_FOUND" || error.code === Code.NotFound)
    ) {
      notFound();
    }
    throw error;
  }
}
