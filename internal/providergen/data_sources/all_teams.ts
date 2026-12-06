import type { DataSource } from "../schema";

export default {
  name: "all_teams",
  description: "List of teams in an organization.",
  api: {
    model: "Team",
    readStrategy: "paginate",
    readMethod: "ListOrganizationTeams",
    readRequestAttributes: ["organization"],
  },
  generate: {
    modelFillers: true,
  },
  attributes: [
    {
      name: "organization",
      type: "string",
      description: "The organization slug or internal ID to list teams for.",
      computedOptionalRequired: "required",
      skipFill: true,
    },
    {
      name: "teams",
      type: "set_nested",
      description: "The teams in this organization.",
      computedOptionalRequired: "computed",
      model: "Team",
      sourceAttribute: [],
      attributes: [
        {
          name: "internal_id",
          type: "string",
          description: "The internal ID of this team.",
          computedOptionalRequired: "computed",
          sourceAttribute: ["Id"],
        },
        {
          name: "slug",
          type: "string",
          description: "The slug of this team.",
          computedOptionalRequired: "computed",
        },
        {
          name: "name",
          type: "string",
          description: "The name of this team.",
          computedOptionalRequired: "computed",
        },
      ],
    },
  ],
} satisfies DataSource;
