import { TextLink } from "~/components/site/actions";
import { eventCalendarPath } from "~/app/portal/_lib/paths";
import { googleCalendarUrl } from "~/lib/calendar";

/** What the two links need of an event: both read one shape. */
type CalendarEvent = Parameters<typeof googleCalendarUrl>[0] & { id: string };

/**
 * The two ways onto a calendar without an email: a prefilled Google Calendar
 * entry, and the event's own .ics file for Apple Calendar and Outlook (Google
 * reads it too). The file link is a plain `<a>` with no `download` attribute:
 * iOS Safari then shows its Add to Calendar sheet, where a download would be
 * saved to Files, and a desktop browser saves it. A fragment, so the page or
 * row that holds it sets the layout. Each name carries the event's title, because a list of events repeats these
 * links once per event.
 */
export function AddToCalendar({ event }: { event: CalendarEvent }) {
  return (
    <>
      <TextLink
        href={googleCalendarUrl(event)}
        external
        className="text-navy-deep font-bold"
      >
        Add to Google Calendar
        <span className="sr-only"> for {event.title}</span>
      </TextLink>
      <TextLink
        href={eventCalendarPath(event.id)}
        plain
        className="text-navy-deep font-bold"
      >
        Add to Apple Calendar or Outlook (.ics)
        <span className="sr-only"> for {event.title}</span>
      </TextLink>
    </>
  );
}
