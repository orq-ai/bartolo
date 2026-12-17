export type ClosedEnum<T extends Readonly<Record<string, string | number>>> = T[keyof T];
