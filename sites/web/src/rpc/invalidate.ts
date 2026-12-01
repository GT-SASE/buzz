"use client";

import type { DescMessage, DescMethodUnary } from "@bufbuild/protobuf";
import { createConnectQueryKey } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";

/**
 * `utils.router.procedure.invalidate()` for a Connect query: marks every query
 * of each method stale, whatever input it was asked with, and refetches the
 * ones on screen. The key leaves out the transport, so the server's prefetch
 * and the browser's hook both match, and the cardinality, so a finite query and
 * an infinite one of the method both do.
 */
export function useInvalidate() {
  const queryClient = useQueryClient();
  return (...methods: DescMethodUnary<DescMessage, DescMessage>[]) =>
    Promise.all(
      methods.map((schema) =>
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({ schema, cardinality: undefined }),
        }),
      ),
    );
}
