export const CAR_TYPES = ["Standard", "XL", "Lux"] as const;

export type CarType = (typeof CAR_TYPES)[number];
