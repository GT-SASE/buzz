/**
 * The web can be deployed before the backend's build has run the migration that
 * adds seats and points. This drops both columns inside a transaction on the
 * test database (TEST_DATABASE_URL), runs the board on that connection and rolls
 * everything back.
 */
import { describe, expect, it, mock } from "bun:test";

mock.module("server-only", () => ({}));

const enabled = Boolean(process.env.DATABASE_URL);

describe.skipIf(!enabled)("the board before the seats migration", () => {
  it("reads every position as one seat and every ballot as one vote", async () => {
    const { pool } = await import("../../packages/auth/src/db");
    const client = await pool.connect();
    mock.module("@buzz/auth/db", () => ({
      pool: {
        query: (text: string, values?: unknown[]) => client.query(text, values),
      },
    }));
    try {
      await client.query("begin");
      await client.query("delete from buzz_election");
      await client.query(
        "alter table buzz_election_position drop column seats",
      );
      await client.query(
        "drop trigger buzz_election_ballot_points on buzz_election_ballot",
      );
      await client.query("alter table buzz_election_ballot drop column points");
      await client.query(
        `insert into buzz_user (id, email, name)
         values ('before-ada', 'before-ada@example.test', 'Ada'),
                ('before-bo', 'before-bo@example.test', 'Bo')`,
      );
      await client.query(
        `insert into buzz_election (id, year, title, phase)
         values ('before', '2090-2091', 'Board', 'published')`,
      );
      await client.query(
        `insert into buzz_election_position (id, "electionId", title, "sortOrder")
         values ('before-president', 'before', 'President', 0)`,
      );
      await client.query(
        `insert into buzz_election_candidate (id, "positionId", "userId", statement, status)
         values ('before-ada', 'before-president', 'before-ada', 's', 'approved'),
                ('before-bo', 'before-president', 'before-bo', 's', 'approved')`,
      );
      await client.query(
        `insert into buzz_election_ballot (id, "positionId", "candidateId")
         values ('before-1', 'before-president', 'before-ada'),
                ('before-2', 'before-president', 'before-ada'),
                ('before-3', 'before-president', 'before-bo')`,
      );

      const { boardFromResults } = await import("~/data/board-seats");
      expect(await boardFromResults()).toEqual([
        { role: "President", name: "Ada", userId: "before-ada" },
      ]);
    } finally {
      await client.query("rollback");
      client.release();
    }
  });
});
