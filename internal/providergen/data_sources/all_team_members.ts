import type { DataSource } from "../schema";

export default {
  name: "all_team_members",
  description:
    "List of members of a team, including invited members who have not accepted yet. Invite and join requests awaiting approval, and deactivated users, are not included.",
  api: {
    model: "TeamMember",
    readStrategy: "paginate",
    readMethod: "ListOrganizationTeamMembers",
    readRequestAttributes: ["organization", "team"],
  },
  generate: {
    modelFillers: true,
  },
  attributes: [
    {
      name: "organization",
      type: "string",
      description: "The organization slug or ID of the team.",
      computedOptionalRequired: "required",
      skipFill: true,
    },
    {
      name: "team",
      type: "string",
      description: "The slug or ID of the team to list members for.",
      computedOptionalRequired: "required",
      skipFill: true,
    },
    {
      name: "members",
      type: "set_nested",
      description: "The members of this team.",
      computedOptionalRequired: "computed",
      model: "TeamMember",
      sourceAttribute: [],
      attributes: [
        {
          name: "id",
          type: "string",
          description:
            "The organization member ID, as used by `sentry_team_member.member_id`.",
          computedOptionalRequired: "computed",
        },
        {
          name: "email",
          type: "string",
          description: "The email of the member.",
          computedOptionalRequired: "computed",
        },
        {
          name: "name",
          type: "string",
          description: "The name of the member.",
          computedOptionalRequired: "computed",
        },
        {
          name: "role",
          type: "string",
          description:
            "The member's team role, or null when the member has the minimum team role given by their organization role.",
          computedOptionalRequired: "computed",
          nullable: true,
          sourceAttribute: ["TeamRole"],
        },
      ],
    },
  ],
} satisfies DataSource;
