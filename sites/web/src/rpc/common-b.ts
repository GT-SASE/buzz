import { timestampDate, type Timestamp } from "@bufbuild/protobuf/wkt";
import {
  NoticeChannel,
  type Notice,
} from "@buzz/contract/gen/buzz/v1/notice_pb";
import { ConnectError } from "@connectrpc/connect";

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

type Violation = {
  field?: { elements?: { fieldName?: string }[] };
  message?: string;
};

const camel = (name: string) =>
  name.replace(/_([a-z0-9])/g, (_, c: string) => c.toUpperCase());

/**
 * The rules an `InvalidArgument` says the input broke, in the order Go reports
 * them (zod's order for the ported schemas), as protovalidate's
 * `buf.validate.Violations` detail carries them. `field` is the form's name for
 * the field (`discordHandle`).
 */
export function violations(error: unknown) {
  const detail = ConnectError.from(error).details.find(
    (d) => "type" in d && d.type === "buf.validate.Violations",
  ) as { debug?: { violations?: Violation[] } } | undefined;
  return (detail?.debug?.violations ?? []).flatMap((violation) =>
    violation.message
      ? [
          {
            field: camel(violation.field?.elements?.[0]?.fieldName ?? ""),
            message: violation.message,
          },
        ]
      : [],
  );
}

/**
 * What a member reads of a failed call: the sentences of the rules their input
 * broke, or else Go's own message, without the `[code]` that `ConnectError.message`
 * puts in front of it.
 */
export function rpcMessage(error: unknown): string {
  const broken = violations(error);
  return broken.length > 0
    ? broken.map(({ message }) => message).join(" ")
    : ConnectError.from(error).rawMessage;
}
