import { Code, ConnectError } from "@connectrpc/connect";
import { notFound } from "next/navigation";

/**
 * The portal's 404 for a call Go answered `NotFound`, as `orNotFound` is for a
 * tRPC call: a missing application or page is a 404, not a thrown error that
 * Next renders as the marketing error page.
 */
export async function orMissing<T>(promise: Promise<T>): Promise<T> {
  try {
    return await promise;
  } catch (error) {
    if (ConnectError.from(error).code === Code.NotFound) notFound();
    throw error;
  }
}
