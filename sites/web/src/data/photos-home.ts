/**
 * Photographs the homepage actually renders. Kept in its own module so compiling
 * `/` does not also decode the about/board JPEGs.
 */

import campusTabling from "../../public/photos/campus-tabling.jpg";
import chinatownTrip from "../../public/photos/chinatown-trip.jpg";
import conventionDelegation from "../../public/photos/convention-delegation.jpeg";
import generalBody from "../../public/photos/general-body.jpg";
import hawksNight from "../../public/photos/hawks-night.jpg";
import origamiSocial from "../../public/photos/origami-social.jpg";
import seattleCareerFair from "../../public/photos/seattle-career-fair.jpg";
import seattleDelegation from "../../public/photos/seattle-delegation.jpg";
import seattleGumWall from "../../public/photos/seattle-gum-wall.jpg";
import seattleWaterfront from "../../public/photos/seattle-waterfront.jpg";
import serviceCards from "../../public/photos/service-cards.jpeg";

export const homePhotos = {
  seattleDelegation: {
    src: seattleDelegation,
    alt: "Around twenty-five SASE GT members in business attire and conference badges posing on a wide concrete staircase under a skylight, on the chapter's October 2026 trip to Seattle.",
  },
  conventionDelegation: {
    src: conventionDelegation,
    alt: "Around twenty SASE GT members posing behind giant SASE letters at the national convention, making heart shapes with their hands.",
  },
  hawksNight: {
    src: hawksNight,
    alt: "SASE GT members standing on the court in red shirts during an Atlanta Hawks game.",
  },
  chinatownTrip: {
    src: chinatownTrip,
    alt: "Nine SASE GT members posing under the Chinatown gate on a chapter trip.",
  },
  campusTabling: {
    src: campusTabling,
    alt: "SASE GT members gathered around an outdoor table on campus at a calligraphy activity in autumn.",
  },
  generalBody: {
    src: generalBody,
    alt: "A lecture hall packed with SASE GT members in business attire, seated across every row.",
  },
} as const;

/**
 * The picture on each program card, by program slug. A card is one link named by
 * its title, so these carry no alt text. `null` is a card set on plain navy.
 */
export const programPhotos = {
  "professional-development": {
    src: seattleCareerFair,
    position: "50% 45%",
  },
  mentorship: { src: seattleGumWall, position: "50% 36%" },
  "technical-projects": null,
  "community-service": { src: serviceCards, position: "50% 30%" },
  socials: { src: origamiSocial, position: "50% 45%" },
  conferences: { src: seattleWaterfront, position: "50% 70%" },
} as const;
