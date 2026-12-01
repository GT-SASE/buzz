import { create } from "@bufbuild/protobuf";
import { createConnectQueryKey } from "@connectrpc/connect-query";
import { Code, ConnectError } from "@connectrpc/connect";
import { renderHook } from "@testing-library/react";
import { describe, expect, it } from "bun:test";

import {
  EventService,
  EventServiceUpcomingRequestSchema,
} from "../../packages/contract/src/gen/buzz/v1/event_pb";
import {
  NoticeChannel,
  NoticeSchema,
} from "../../packages/contract/src/gen/buzz/v1/notice_pb";
import { rpcWrapper } from "../helpers/rpc";

const { toNotice } = await import("../../sites/web/src/rpc/common");
const { isUnauthenticated } = await import("../../sites/web/src/rpc/errors");
const { useInvalidate } = await import("../../sites/web/src/rpc/invalidate");

describe("isUnauthenticated", () => {
  it("tells a signed-out member by code", () => {
    expect(
      isUnauthenticated(new ConnectError("UNAUTHORIZED", Code.Unauthenticated)),
    ).toBe(true);
    expect(isUnauthenticated(new ConnectError("no", Code.NotFound))).toBe(
      false,
    );
    expect(isUnauthenticated(new Error("no"))).toBe(false);
  });
});

describe("toNotice", () => {
  it("is the shape noticeToast reads, and an unset one sent nothing", () => {
    expect(
      toNotice(
        create(NoticeSchema, {
          sent: 3,
          failed: 1,
          skipped: 2,
          channel: NoticeChannel.POSTED,
        }),
      ),
    ).toEqual({ sent: 3, failed: 1, skipped: 2, channel: "posted" });
    expect(toNotice(undefined)).toEqual({
      sent: 0,
      failed: 0,
      skipped: 0,
      channel: "off",
    });
    expect(
      toNotice(create(NoticeSchema, { channel: NoticeChannel.FAILED })).channel,
    ).toBe("failed");
  });
});

describe("useInvalidate", () => {
  it("marks every answer of a method stale, whatever input or cardinality it was asked with", async () => {
    const { wrapper, queryClient } = rpcWrapper(() => undefined);
    const schema = EventService.method.upcoming;
    const finite = createConnectQueryKey({
      schema,
      cardinality: "finite",
      input: create(EventServiceUpcomingRequestSchema, {}),
    });
    const infinite = createConnectQueryKey({
      schema,
      cardinality: "infinite",
      input: create(EventServiceUpcomingRequestSchema, {}),
    });
    queryClient.setQueryData(finite, {});
    queryClient.setQueryData(infinite, {});
    const { result } = renderHook(() => useInvalidate(), { wrapper });

    await result.current(schema);

    expect(queryClient.getQueryState(finite)?.isInvalidated).toBe(true);
    expect(queryClient.getQueryState(infinite)?.isInvalidated).toBe(true);
  });
});
