import { timestampDate, type Timestamp } from "@bufbuild/protobuf/wkt";
import {
  NoticeChannel,
  type Notice,
} from "@buzz/contract/gen/buzz/v1/notice_pb";

import type { Notice as PortalNotice } from "~/app/portal/_lib/notice";

/**
 * Both directions of one enum: Go's number and the string the UI has always
 * used for it. A number outside the table is a contract the web was not built
 * for, so it throws where the answer is read, never as a blank label.
 */
export function enumMap<E extends number, N extends string>(
  pairs: readonly (readonly [E, N])[],
) {
  const names = new Map<number, N>(pairs);
  const values = new Map<N, E>(pairs.map(([value, name]) => [name, value]));
  return {
    name: (value: number): N => {
      const name = names.get(value);
      if (name === undefined) throw new Error(`Unknown enum value ${value}.`);
      return name;
    },
    value: (name: N): E => {
      const value = values.get(name);
      if (value === undefined) throw new Error(`Unknown enum name ${name}.`);
      return value;
    },
  };
}

/** An instant Go left unset, as the `null` the procedures answered. */
export function toDate(timestamp: Timestamp | undefined): Date | null {
  return timestamp ? timestampDate(timestamp) : null;
}

/** An instant of a column that cannot be null: unset is a broken answer. */
export function toRequiredDate(timestamp: Timestamp | undefined): Date {
  if (!timestamp) throw new Error("Expected a timestamp.");
  return timestampDate(timestamp);
}

const channel = enumMap([
  [NoticeChannel.POSTED, "posted"],
  [NoticeChannel.FAILED, "failed"],
  [NoticeChannel.OFF, "off"],
] as const);

/**
 * What `noticeToast` reads. The change is saved whatever the notice says, so a
 * notice that names no channel is read as "off", never as a failure of the call.
 */
export function toNotice(notice: Notice | undefined): PortalNotice {
  return {
    sent: notice?.sent ?? 0,
    failed: notice?.failed ?? 0,
    skipped: notice?.skipped ?? 0,
    channel:
      !notice || notice.channel === NoticeChannel.UNSPECIFIED
        ? "off"
        : channel.name(notice.channel),
  };
}
