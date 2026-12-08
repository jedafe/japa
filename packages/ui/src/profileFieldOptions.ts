export const profileProfessionOptions = [
	'Software Engineer', 'Product Manager', 'Designer', 'Data Scientist',
	'Doctor / Physician', 'Nurse / Midwife', 'Pharmacist', 'Dentist',
	'Teacher / Lecturer', 'Professor / Academic', 'Student',
	'Engineer (Civil/Mechanical/Electrical)', 'Architect',
	'Accountant / Auditor', 'Banker / Financial Analyst',
	'Lawyer / Solicitor', 'Journalist / Media',
	'Entrepreneur / Founder', 'Trader / Business Owner',
	'Civil Servant', 'Military / Paramilitary',
	'Pilot / Aviation', 'Logistics / Supply Chain',
	'Chef / Hospitality', 'Driver / Transport',
	'Artisan / Skilled Trade', 'Farmer / Agriculture',
	'Artist / Creative', 'Musician / Entertainer',
	'NGO / Social Worker', 'Clergy / Religious Worker',
	'Real Estate Agent', 'Sales / Marketing', 'HR / Recruiter',
	'Customer Support', 'Security Professional', 'Other'
].map((value) => ({ value, label: value }));

export const profileEducationOptions = [
	'No formal education', 'Primary school', 'Secondary school (SSCE/WAEC)',
	'Vocational / Trade certificate', 'OND / NCE', 'HND',
	"Bachelor's degree (BSc/BA/BEng)", 'Postgraduate diploma (PGD)',
	"Master's degree (MSc/MA/MBA)", 'Doctorate (PhD/MD)', 'Other'
].map((value) => ({ value, label: value }));
