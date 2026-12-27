# Officer handover checklist

Do this once a year, after elections and before the old board leaves. No coding is needed.

## 1. Keep two super admins

A super admin is the only person who can give or remove officer access.

- Always have at least two, and one of them should not be graduating this year.
- To make your replacement a super admin: give them officer access first (step 3), then choose **Super admin** from the role menu on the same screen.
- Nobody can change their own role. Before you leave, ask your replacement to remove your access.

## 2. Publish the election results

1. Sign in to the site and open **Officer**, then **Elections**.
2. Close voting, check the counts, then publish. Publishing updates the public board page and emails the members who checked in this school year. Run the yearly election as one election. A special election should cover only the seats it fills, and be published before you create the next yearly one.
3. Publish the yearly election before July 25, and create fall elections after it.

Winning an election does **not** give officer access. Do step 3 next.

### Positions more than one person wins

Add **Events Director** once, not three times: while nominations are open, open **Edit positions** and set **How many people win?** to 3. Everyone running for it is then on one ballot. The number cannot change once voting opens, and the **Open voting** step lists every position with more than one winner, so check it there. A scheduled opening does not ask: set the winners before you set a time.

- Each voter ranks up to 3 people, and 1st choice gets 3 points, 2nd 2 and 3rd 1. The 3 highest totals win.
- **Not confirmed by the board yet (December 2026).** Ask the board to agree to this before nominations open for the first ranked election, then replace this line with the date they agreed. Tell them two things. Someone most people rank 2nd can beat someone a few people rank 1st: four 2nd choices are 8 points, two 1st choices are 6. A voter may also rank only one or two people, and the points they leave out go to nobody. If the board wants another method, the code has to change before voting opens.
- With only one or two voters, the results can show how they ranked.
- **Tied for the last seat** means the site does not pick: settle who holds it, then give that person access. Give the clear winners access before you publish a runoff.
- To fill one of the seats later, run a special election with the same position title.
- After a special election, remove access for the person who left (step 3): until then the site may drop the wrong Events Director.

## 3. Give and remove access

Open **Officer**, then **Officer handover** (super admins only).

- Check the line that says which election results the screen used. A special election covers only its own seats.
- **Winners without officer access:** press **Give officer access** for each. If a seat says **Tied for**, settle who holds it first. Seats under **No winner** need filling another way.
- **Officers and super admins:** read the "Review" notes (graduation year passed, graduates this year, or no seat in those results). They are only suggestions. Press **Remove access** for people who have left the board. Some officers are not elected, so check before removing.
- Everything you change is recorded under **Audit log**.

## 4. Set up SASE KIN for the new semester

Each fall and spring, open **Officer**, then **SASE KIN**. New semesters start with no groups: press **Copy last semester's groups** or create new ones. Members join again each semester.

Also open **Site content** and update what changed. Save before you open another page. Earlier versions stay visible to officers, so never put private details there.

## 5. Accounts and privacy

- A member can remove their own account in **Settings**. A super admin can remove one from the member's page. It cannot be undone.
- Anyone who has been an officer asks a super admin to remove their account. A candidate cannot be removed while voting is open.
- Restoring a database backup brings removed people back. Remove them again.
- Never share a password in chat or email. Use the chapter's password manager, if it has one.

## 6. Outside accounts

Each of these must belong to the chapter, not to one person, and have **two people** who can sign in.

**Do not fill in this table here.** This page is public, and the names would show strangers whom to target. Copy the table to a private document only officers can open, fill it in there, and update it every year.

| Account | What it does | Person 1 | Person 2 |
| --- | --- | --- | --- |
| Vercel | Hosts the website |  |  |
| GitHub organization | Holds the website's code. Two people need the **Owner** role: access to the code alone is not enough |  |  |
| Google Cloud sign-in client | Makes "Sign in with Google" work |  |  |
| Postgres host | Stores member and event data |  |  |
| Email sender | Sends the site's emails |  |  |
| Discord app | Runs the chapter's Discord bot |  |  |

Before an officer leaves: add their replacement to every account they are on, check the replacement can sign in, then remove the person leaving.

## 7. Try the site on a phone

Do this before the first event of each semester, signed in as an officer, on an iPhone (Safari) and an Android phone if you can. Automatic checks do not cover the signed-in pages on a real phone.

- [ ] Start a new event: with the keyboard open, you can still reach every field and the save button. Close it without saving.
- [ ] The bar at the bottom stays visible and is not covered by the browser's own bar while you scroll.
- [ ] Each **More** menu opens, scrolls and closes.
- [ ] The portal home page looks right while an event's check-in is open, and again after you check in.
- [ ] The check-in scanner shows the whole camera view with the phone upright and sideways, and reads a code.
- [ ] **Site content** opens and a section can be edited. Close it without saving.

If something is wrong, take a screenshot and send it, with the phone model, to whoever looks after the website.
