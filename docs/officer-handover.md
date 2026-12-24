# Officer handover checklist

Do this once a year, after elections and before the old board leaves. No coding is needed.

## 1. Keep two super admins

A super admin is the only person who can give or remove officer access.

- Always have at least two, and one of them should not be graduating this year.
- Nobody can change their own role. Before you leave, make your replacement a super admin and ask them to remove your access.

## 2. Publish the election results

1. Sign in to the site and open **Officer**, then **Elections**.
2. Close voting, check the counts, then publish. Publishing updates the public board page and emails the members who checked in this school year.

Winning an election does **not** give officer access. Do step 3 next.

## 3. Give and remove access

Open **Officer**, then **Officer handover** (super admins only).

- **Winners without officer access:** press **Give officer access** for each.
- **Officers and super admins:** read the "Review" notes (graduation year passed, or no seat in the latest election). They are only suggestions. Press **Remove access** for people who have left the board. Some officers are not elected, so check before removing.
- Everything you change is recorded under **Audit log**.

## 4. Set up SASE KIN for the new semester

Each fall and spring, open **Officer**, then **SASE KIN**. New semesters start with no groups: press **Copy last semester's groups** or create new ones. Members join again each semester.

## 5. Accounts and privacy

- A member can remove their own account in **Settings**. A super admin can remove one from the member's page. It cannot be undone.
- Never share a password in chat or email. Use the chapter's password manager, if it has one.

## 6. Outside accounts

Each of these must belong to the chapter, not to one person, and have **two people** who can sign in. Fill in the blanks and update them every year.

| Account | What it does | Person 1 | Person 2 |
| --- | --- | --- | --- |
| Vercel | Hosts the website |  |  |
| GitHub | Holds the website's code |  |  |
| Google Cloud sign-in client | Makes "Sign in with Google" work |  |  |
| Postgres host | Stores member and event data |  |  |
| Email sender | Sends the site's emails |  |  |
| Discord app | Runs the chapter's Discord bot |  |  |

Before an officer leaves: add their replacement to every account they are on, check the replacement can sign in, then remove the person leaving.
