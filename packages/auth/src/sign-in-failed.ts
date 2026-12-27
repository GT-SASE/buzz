/**
 * Where a sign-in that did not finish lands: a route of the web app that sends
 * the visitor back to the sign-in card, with the page they were headed for.
 * Auth.js's own pages have no way back to the site, and the form action in our
 * content policy stops their Google button.
 */
export const SIGN_IN_FAILED = "/portal/signin/failed";
