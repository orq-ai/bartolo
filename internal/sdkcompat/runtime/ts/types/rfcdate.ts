export class RFCDate {
  private serialized: string;
  static today(): RFCDate {
    return new RFCDate(new Date());
  }
  constructor(date: Date | string) {
    if (typeof date === "string" && !/^\d{4}-\d\d-\d\d$/.test(date))
      throw new RangeError("Expected YYYY-MM-DD");
    this.serialized = new Date(date).toISOString().slice(0, 10);
  }
  toJSON(): string {
    return this.serialized;
  }
  toString(): string {
    return this.serialized;
  }
}
