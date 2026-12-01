"use client";

import type { DescMethodUnary } from "@bufbuild/protobuf";
import { createConnectQueryKey } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";

/**
 * Marks every query of these methods stale, whatever their input, and refetches
 * the ones a page is showing.
 */
export function useInvalidate() {
  const queryClient = useQueryClient();
  return (...methods: DescMethodUnary[]) =>
    Promise.all(
      methods.map((schema) =>
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({ schema, cardinality: undefined }),
        }),
      ),
    );
}
