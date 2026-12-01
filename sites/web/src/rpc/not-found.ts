import { notFound } from "next/navigation";

import { isNotFound } from "./events";

/**
 * A missing event should be the portal 404, not a thrown error that Next renders
 * as the marketing error page. Go's `NotFound` reaches a server component as a
 * `ConnectError`, so this checks its code, where `_lib/missing` reads a tRPC
 * error's.
 */
export async function orNotFound<T>(promise: Promise<T>): Promise<T> {
  try {
    return await promise;
  } catch (error) {
    if (isNotFound(error)) notFound();
    throw error;
  }
}
