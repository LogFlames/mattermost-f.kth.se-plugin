export default function formatUTC(value) {
    const date = new Date(value);
    if (Number.isNaN(date.getTime())) {
        return 'Invalid timestamp';
    }
    return date.toISOString().replace('T', ' ').replace('.000Z', ' UTC').replace('Z', ' UTC');
}
